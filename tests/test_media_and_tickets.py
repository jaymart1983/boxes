"""Tests for photo/video uploads, ffmpeg keyframe extraction, spatial wall tagging, and upload tickets."""

from __future__ import annotations

from pathlib import Path

from fastapi.testclient import TestClient

from tests.conftest import make_test_jpeg, make_test_mp4


def test_photo_video_keyframes_and_location_wall_tagging(
    authed_client: TestClient,
    tmp_path: Path,
) -> None:
    loc = authed_client.post("/api/locations", json={"name": "Unit 7 - Left Wall"}).json()
    box = authed_client.post("/api/boxes", json={"box_number": 14, "title": "Kitchen"}).json()

    # 1. Upload box photo
    photo_bytes = make_test_jpeg(color=(20, 140, 60))
    up_photo = authed_client.post(
        "/api/media/upload",
        data={"scope": "box", "box_ref": "14", "caption": "Open top view", "visual_notes": "Green folded fabric"},
        files={"file": ("box14.jpg", photo_bytes, "image/jpeg")},
    )
    assert up_photo.status_code == 201
    media_photo = up_photo.json()["media"]
    assert media_photo["thumb_url"]
    assert media_photo["medium_url"]
    assert authed_client.get(media_photo["thumb_url"]).status_code == 200
    assert authed_client.get(media_photo["medium_url"]).status_code == 200

    # 2. Upload real 3-second MP4 walkthrough video -> ffmpeg extracts keyframes automatically!
    mp4_bytes = make_test_mp4(tmp_path, seconds=3)
    up_vid = authed_client.post(
        "/api/media/upload",
        data={
            "scope": "box",
            "box_ref": "14",
            "caption": "Walkthrough video",
            "transcript": "Box 14 has the waffle maker and holiday napkins",
        },
        files={"file": ("box14.mp4", mp4_bytes, "video/mp4")},
    )
    assert up_vid.status_code == 201
    vid = up_vid.json()["media"]
    assert vid["media_kind"] == "video"
    assert vid["duration_sec"] is not None and vid["duration_sec"] >= 2.0
    assert len(vid["keyframes"]) >= 1
    assert authed_client.get(vid["keyframes"][0]["image_url"]).status_code == 200

    # Transcript search finds Box #14
    hit = authed_client.get("/api/search?q=waffle+maker").json()
    assert any(b["box_number"] == 14 for b in hit["boxes"])

    # 3. Upload wide storage-unit overview photo and tag giant visible box #14
    wall_up = authed_client.post(
        "/api/media/upload",
        data={"scope": "location", "location_id": str(loc["id"]), "caption": "Left wall stack"},
        files={"file": ("wall.jpg", make_test_jpeg(color=(180, 140, 90)), "image/jpeg")},
    )
    assert wall_up.status_code == 201
    wall_media_id = wall_up.json()["media"]["id"]

    tagged = authed_client.post(
        f"/api/locations/photos/{wall_media_id}/tags",
        json={
            "tags": [{"box_ref": "14", "position_hint": "Bottom left under Box 19"}],
            "update_box_location": True,
        },
    )
    assert tagged.status_code == 200

    refreshed = authed_client.get(f"/api/boxes/{box['box_number']}").json()
    assert refreshed["location_id"] == loc["id"]
    assert refreshed["position_hint"] == "Bottom left under Box 19"
    assert len(refreshed["spotted_in_location_photos"]) == 1
    assert refreshed["spotted_in_location_photos"][0]["media"]["id"] == wall_media_id


def test_picture_driven_disposition_snap(authed_client: TestClient) -> None:
    snap = authed_client.post(
        "/api/dispositions/snap",
        data={"disposition": "donated"},
        files={"file": ("goodwill_pile.jpg", make_test_jpeg(color=(120, 60, 40)), "image/jpeg")},
    )
    assert snap.status_code == 201
    disp = snap.json()["disposition"]
    assert disp["disposition"] == "donated"
    assert disp["name"] == "Donated items"
    assert len(disp["media"]) == 1
    media_id = disp["media"][0]["id"]

    listed = authed_client.get("/api/dispositions?disposition=donated").json()["dispositions"]
    assert len(listed) == 1
    assert listed[0]["media"][0]["id"] == media_id
    assert authed_client.get(listed[0]["thumb_url"]).status_code == 200

    # Deleting the disposition cleans up its attached media
    assert authed_client.delete(f"/api/dispositions/{disp['id']}").status_code == 200
    assert authed_client.get(f"/api/media/{media_id}/thumb").status_code == 404

