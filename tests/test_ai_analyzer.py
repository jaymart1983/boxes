"""Tests for server-side Gemini multimodal video/photo auto-analyzer and PWA share target."""

from __future__ import annotations

import json
import subprocess
import tempfile
from dataclasses import replace
from pathlib import Path

import httpx
from fastapi.testclient import TestClient

from moving.media.analyzer import analyze_media_asset
from tests.conftest import make_test_jpeg


def _make_tiny_mp4() -> bytes:
    with tempfile.TemporaryDirectory() as tmp:
        out = Path(tmp) / "clip.mp4"
        subprocess.run(
            [
                "ffmpeg",
                "-y",
                "-f",
                "lavfi",
                "-i",
                "color=c=green:s=160x120:d=1",
                "-f",
                "lavfi",
                "-i",
                "anullsrc=r=16000:cl=mono",
                "-t",
                "1",
                "-c:v",
                "libx264",
                "-pix_fmt",
                "yuv420p",
                "-c:a",
                "aac",
                str(out),
            ],
            check=True,
            capture_output=True,
        )
        return out.read_bytes()


def test_ai_video_analysis_auto_catalogs_box_and_deduplicates(authed_client: TestClient) -> None:
    mp4 = _make_tiny_mp4()

    # Upload an unassigned inbox walkthrough video (no box number typed by user!)
    up = authed_client.post(
        "/api/media/upload",
        data={"scope": "inbox", "auto_analyze": "false"},
        files={"file": ("walkthrough.mp4", mp4, "video/mp4")},
    )
    assert up.status_code == 201
    media = up.json()["media"]
    assert media["media_kind"] == "video"
    assert media["scope"] == "inbox"
    assert media["ai_status"] == "none"

    # Without GEMINI_API_KEY configured, /analyze returns a clean 400
    no_key = authed_client.post(f"/api/media/{media['id']}/analyze")
    assert no_key.status_code == 400

    # Simulate Gemini 2.5 Flash watching the video & listening to narration
    captured_headers: dict[str, str] = {}

    def fake_gemini(request: httpx.Request) -> httpx.Response:
        captured_headers.update(dict(request.headers))
        assert request.url.host == "generativelanguage.googleapis.com"
        assert request.url.path.endswith(":generateContent")
        body = json.loads(request.content.decode("utf-8"))
        parts = body["contents"][0]["parts"]
        # Media part comes first, text prompt second
        assert "inlineData" in parts[0]
        assert parts[0]["inlineData"]["mimeType"] == "video/mp4"
        assert "text" in parts[1]

        ai_payload = {
            "detected_scope": "box",
            "box_number": 14,
            "box_title": "Kitchen Linens & Cookware",
            "category_room": "Kitchen",
            "is_fragile": True,
            "is_priority": False,
            "location_name": "Public Storage",
            "position_hint": "bottom-left under Box 19",
            "caption": "Walkthrough of Box 14 kitchen linens and cast iron",
            "transcript": "This is box fourteen. Inside we have the green tablecloth and our cast iron skillet.",
            "visual_notes": "Cardboard box labeled 14 in black marker. Folded dark green cotton tablecloth on left, black cast iron skillet wrapped in newspaper, red oven mitts in background.",
            "items": [
                {"name": "Green tablecloth", "quantity": 1, "color_details": "Dark green cotton", "category": "Linens"},
                {"name": "Cast iron skillet", "quantity": 1, "color_details": "Black", "category": "Cookware"},
            ],
            "wall_box_tags": [],
            "disposition": None,
        }
        return httpx.Response(
            200,
            json={"candidates": [{"content": {"parts": [{"text": json.dumps(ai_payload)}]}}]},
        )

    app = authed_client.app
    settings_with_key = replace(app.state.settings, gemini_api_key="test-gemini-key")

    with httpx.Client(transport=httpx.MockTransport(fake_gemini)) as mock_http:
        analyzed = analyze_media_asset(
            app.state.db,
            app.state.media_storage,
            settings_with_key,
            int(media["id"]),
            http_client=mock_http,
        )

    assert captured_headers.get("x-goog-api-key") == "test-gemini-key"
    assert analyzed["ai_status"] == "done"
    assert analyzed["scope"] == "box"
    assert analyzed["box_number"] == 14
    assert "Box #14" in analyzed["ai_summary"]
    assert "green tablecloth" in analyzed["transcript"].lower()
    assert "red oven mitts" in analyzed["visual_notes"].lower()

    # Box #14 was auto-created with items, location, fragile flag, and searchable visual notes
    box = authed_client.get("/api/boxes/14").json()
    assert box["title"] == "Kitchen Linens & Cookware"
    assert box["category_room"] == "Kitchen"
    assert box["is_fragile"] is True
    assert box["location_path"] == "Public Storage"
    assert box["position_hint"] == "bottom-left under Box 19"
    assert len(box["items"]) == 2

    # Unlisted background item ("red oven mitts") is immediately searchable!
    search = authed_client.get("/api/search", params={"q": "red oven mitts"}).json()
    assert any(b["box_number"] == 14 for b in search["boxes"])

    # Manual edit on box title is preserved if re-analyzed, and items are not duplicated
    authed_client.patch("/api/boxes/14", json={"title": "My Custom Kitchen Box"})
    with httpx.Client(transport=httpx.MockTransport(fake_gemini)) as mock_http:
        analyze_media_asset(
            app.state.db,
            app.state.media_storage,
            settings_with_key,
            int(media["id"]),
            http_client=mock_http,
        )
    box_after = authed_client.get("/api/boxes/14").json()
    assert box_after["title"] == "My Custom Kitchen Box"
    assert len(box_after["items"]) == 2


def test_ai_analysis_labels_snapped_disposition_and_share_target_fallback(authed_client: TestClient) -> None:
    jpg = make_test_jpeg(color=(160, 110, 60))

    # 1-tap Donated photo snap creates placeholder "Donated item (photo)"
    snap = authed_client.post(
        "/api/dispositions/snap",
        data={"disposition": "donated"},
        files={"file": ("table.jpg", jpg, "image/jpeg")},
    )
    assert snap.status_code == 201
    disp_id = snap.json()["disposition"]["id"]
    media_id = snap.json()["disposition"]["media"][0]["id"]

    def fake_gemini(_req: httpx.Request) -> httpx.Response:
        ai_payload = {
            "detected_scope": "disposition",
            "box_number": None,
            "box_title": "",
            "category_room": "",
            "is_fragile": False,
            "is_priority": False,
            "location_name": "",
            "position_hint": "",
            "caption": "Walnut wooden coffee table for Goodwill",
            "transcript": "",
            "visual_notes": "Mid-century walnut brown wooden coffee table on driveway.",
            "items": [],
            "wall_box_tags": [],
            "disposition": {
                "kind": "donated",
                "name": "Walnut coffee table",
                "color_details": "Walnut brown",
                "recipient_or_buyer": "Goodwill",
                "notes": "Minor scratches on top",
            },
        }
        return httpx.Response(
            200,
            json={"candidates": [{"content": {"parts": [{"text": json.dumps(ai_payload)}]}}]},
        )

    app = authed_client.app
    settings_with_key = replace(app.state.settings, gemini_api_key="test-gemini-key")
    with httpx.Client(transport=httpx.MockTransport(fake_gemini)) as mock_http:
        analyzed = analyze_media_asset(
            app.state.db,
            app.state.media_storage,
            settings_with_key,
            int(media_id),
            http_client=mock_http,
        )

    assert analyzed["ai_status"] == "done"
    disps = authed_client.get("/api/dispositions").json()["dispositions"]
    match = [d for d in disps if d["id"] == disp_id][0]
    assert match["name"] == "Walnut coffee table"
    assert match["color_details"] == "Walnut brown"
    assert match["recipient_or_buyer"] == "Goodwill"

    # Server-side PWA Web Share Target fallback route accepts shared photos and redirects 303 to /inbox
    share_resp = authed_client.post(
        "/share-target",
        data={"title": "Shared from phone"},
        files={"media": ("shared.jpg", jpg, "image/jpeg")},
        follow_redirects=False,
    )
    assert share_resp.status_code == 303
    assert share_resp.headers["location"] == "/inbox?uploaded=1"
