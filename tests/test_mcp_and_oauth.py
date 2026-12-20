"""End-to-end tests for OAuth 2.1 (Gemini + Claude CIMD), Personal Access Tokens, /mcp tools, contact sheets, and single-use upload tickets."""

from __future__ import annotations

import base64
import json
from urllib.parse import parse_qs, urlsplit

from fastapi.testclient import TestClient

from moving.auth.crypto import pkce_s256
from tests.conftest import make_test_jpeg


def _mcp_call(client: TestClient, token: str, method: str, params: dict | None = None, req_id: int = 1):
    payload: dict = {"jsonrpc": "2.0", "id": req_id, "method": method}
    if params is not None:
        payload["params"] = params
    return client.post(
        "/mcp",
        json=payload,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/json, text/event-stream",
            "Content-Type": "application/json",
        },
    )


def _extract_tool_json(resp) -> dict:
    assert resp.status_code == 200, resp.text
    body = resp.json()
    assert "result" in body, body
    result = body["result"]
    assert not result.get("isError"), result
    if "structuredContent" in result and result["structuredContent"] is not None:
        return result["structuredContent"]
    text = result["content"][0]["text"]
    return json.loads(text)


def test_oauth21_gemini_flow_and_refresh_rotation(authed_client: TestClient) -> None:
    # Discovery documents
    prm = authed_client.get("/.well-known/oauth-protected-resource/mcp")
    assert prm.status_code == 200
    assert prm.json()["resource"] == "http://127.0.0.1:8000/mcp"

    asm = authed_client.get("/.well-known/oauth-authorization-server")
    assert asm.status_code == 200
    assert asm.json()["authorization_endpoint"] == "http://127.0.0.1:8000/authorize"

    # Unauthenticated /mcp returns 401 with resource_metadata challenge
    unauth = authed_client.post("/mcp", json={"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
    assert unauth.status_code == 401
    assert "resource_metadata=" in unauth.headers["www-authenticate"]

    # Create Gemini OAuth client in Settings
    created = authed_client.post(
        "/api/settings/oauth-clients",
        json={"client_name": "Gemini", "redirect_uris": []},
    )
    assert created.status_code == 201
    cid = created.json()["client_id"]
    csec = created.json()["client_secret"]

    # Gemini sends a Google redirect URI + long state (>1000 chars) + PKCE S256
    verifier = "a" * 64
    challenge = pkce_s256(verifier)
    long_state = "s" * 1200
    redirect_uri = "https://oauth-redirect.googleusercontent.com/r/moving-connector"

    auth_get = authed_client.get(
        "/authorize",
        params={
            "response_type": "code",
            "client_id": cid,
            "redirect_uri": redirect_uri,
            "code_challenge": challenge,
            "code_challenge_method": "S256",
            "scope": "moving:read moving:write offline_access",
            "state": long_state,
            "resource": "http://127.0.0.1:8000/mcp",
        },
        follow_redirects=False,
    )
    assert auth_get.status_code == 200
    assert "Connect Gemini" in auth_get.text

    # Approve consent
    consent = authed_client.post(
        "/authorize",
        data={
            "decision": "approve",
            "client_id": cid,
            "redirect_uri": redirect_uri,
            "code_challenge": challenge,
            "scope": "moving:read moving:write",
            "state": long_state,
            "resource": "http://127.0.0.1:8000/mcp",
        },
        follow_redirects=False,
    )
    assert consent.status_code == 302
    cb_qs = parse_qs(urlsplit(consent.headers["location"]).query)
    code = cb_qs["code"][0]
    assert cb_qs["state"][0] == long_state

    # Exchange code for access + refresh tokens
    tok = authed_client.post(
        "/token",
        data={
            "grant_type": "authorization_code",
            "client_id": cid,
            "client_secret": csec,
            "code": code,
            "redirect_uri": redirect_uri,
            "code_verifier": verifier,
        },
    )
    assert tok.status_code == 200
    tok_json = tok.json()
    access = tok_json["access_token"]
    refresh = tok_json["refresh_token"]
    assert access.startswith("mm_at_")
    assert refresh.startswith("mm_rt_")

    # Call /mcp tools/list with OAuth access token
    tools_resp = _mcp_call(authed_client, access, "tools/list")
    assert tools_resp.status_code == 200
    tool_names = {t["name"] for t in tools_resp.json()["result"]["tools"]}
    assert {
        "get_workflow_guide",
        "search_inventory",
        "get_photo",
        "get_contact_sheet",
        "create_upload_ticket",
        "tag_boxes_in_location_photo",
        "update_disposition",
    } <= tool_names

    guide = _extract_tool_json(
        _mcp_call(authed_client, access, "tools/call", {"name": "get_workflow_guide", "arguments": {}})
    )
    assert guide["google_photos_cleanup"]["add_to_album"] is True
    assert guide["google_photos_cleanup"]["archive_from_main_feed"] is True
    assert "archive" in guide["instructions"].lower()

    # Rotate refresh token; old refresh token can no longer be reused
    rot = authed_client.post(
        "/token",
        data={
            "grant_type": "refresh_token",
            "client_id": cid,
            "client_secret": csec,
            "refresh_token": refresh,
        },
    )
    assert rot.status_code == 200
    assert rot.json()["access_token"] != access

    reuse = authed_client.post(
        "/token",
        data={
            "grant_type": "refresh_token",
            "client_id": cid,
            "client_secret": csec,
            "refresh_token": refresh,
        },
    )
    assert reuse.status_code == 400


def test_pat_mcp_upload_ticket_visual_contact_sheet_and_watermarks(authed_client: TestClient) -> None:
    # Mint read-write PAT for Antigravity
    pat_rw = authed_client.post(
        "/api/settings/tokens",
        json={"name": "Antigravity RW", "scopes": ["moving:read", "moving:write"]},
    ).json()["token"]
    assert pat_rw.startswith("mm_pat_")

    # Mint read-only PAT to verify scope enforcement
    pat_ro = authed_client.post(
        "/api/settings/tokens",
        json={"name": "Read Only", "scopes": ["moving:read"]},
    ).json()["token"]

    # Read-only PAT cannot call write tool
    ro_fail = _mcp_call(
        authed_client,
        pat_ro,
        "tools/call",
        {"name": "upsert_box", "arguments": {"box_number": 50, "title": "Denied"}},
    )
    assert ro_fail.status_code == 200
    assert ro_fail.json()["result"].get("isError") is True

    # Create Box 21 and add items via MCP
    b21 = _extract_tool_json(
        _mcp_call(
            authed_client,
            pat_rw,
            "tools/call",
            {
                "name": "upsert_box",
                "arguments": {
                    "box_number": 21,
                    "title": "Holiday & Linens",
                    "category_room": "Dining",
                    "location_name": "Storage Unit 12",
                },
            },
        )
    )
    assert b21["box_number"] == 21

    _extract_tool_json(
        _mcp_call(
            authed_client,
            pat_rw,
            "tools/call",
            {
                "name": "add_box_items",
                "arguments": {
                    "box_ref": "21",
                    "items": [{"name": "Waffle iron", "color_details": "Silver"}],
                },
            },
        )
    )

    # Mint a single-use upload ticket via MCP for Box 21 photo (including unlisted visual_notes!)
    ticket = _extract_tool_json(
        _mcp_call(
            authed_client,
            pat_rw,
            "tools/call",
            {
                "name": "create_upload_ticket",
                "arguments": {
                    "target_scope": "box",
                    "box_ref": "21",
                    "media_kind": "photo",
                    "expected_filename": "box21_open.jpg",
                    "caption": "Open top of Box 21",
                    "visual_notes": "Folded green tablecloth tucked in bottom-left corner",
                },
            },
        )
    )
    assert ticket["upload_path"].startswith("/api/uploads/t/mm_up_")

    # Upload raw photo bytes using the one-time ticket (no OAuth header needed!)
    img_bytes = make_test_jpeg(color=(16, 128, 48))
    saved_cookies = dict(authed_client.cookies)
    authed_client.cookies.clear()
    try:
        put_resp = authed_client.put(
            ticket["upload_path"],
            content=img_bytes,
            headers={"Content-Type": "image/jpeg"},
        )
    finally:
        authed_client.cookies.update(saved_cookies)
    assert put_resp.status_code == 201
    media_id = put_resp.json()["media"]["id"]

    # Reusing the single-use upload ticket must fail (404)
    put_again = authed_client.put(ticket["upload_path"], content=img_bytes)
    assert put_again.status_code == 404

    # Search via MCP for "green tablecloth" -> hits Box 21 via visual_notes!
    found = _extract_tool_json(
        _mcp_call(
            authed_client,
            pat_ro,
            "tools/call",
            {"name": "search_inventory", "arguments": {"query": "green tablecloth"}},
        )
    )
    assert any(b["box_number"] == 21 for b in found["boxes"])

    # Pull inline photo via MCP get_photo -> returns TextContent metadata + ImageContent!
    photo_resp = _mcp_call(
        authed_client,
        pat_ro,
        "tools/call",
        {"name": "get_photo", "arguments": {"media_id": media_id, "size": "medium"}},
    )
    assert photo_resp.status_code == 200
    contents = photo_resp.json()["result"]["content"]
    img_blocks = [c for c in contents if c["type"] == "image"]
    assert len(img_blocks) == 1
    assert img_blocks[0]["mimeType"] == "image/jpeg"
    assert len(base64.b64decode(img_blocks[0]["data"])) > 100

    # Pull labeled contact sheet via MCP get_contact_sheet
    sheet_resp = _mcp_call(
        authed_client,
        pat_ro,
        "tools/call",
        {"name": "get_contact_sheet", "arguments": {"media_ids": [media_id]}},
    )
    assert sheet_resp.status_code == 200
    sheet_contents = sheet_resp.json()["result"]["content"]
    sheet_imgs = [c for c in sheet_contents if c["type"] == "image"]
    assert len(sheet_imgs) == 1
    assert len(base64.b64decode(sheet_imgs[0]["data"])) > 200

    # Watermark round-trip
    _extract_tool_json(
        _mcp_call(
            authed_client,
            pat_rw,
            "tools/call",
            {
                "name": "set_ingest_watermark",
                "arguments": {"source_key": "google_photos_moving", "cursor_value": "2026-12-19T18:00:00Z"},
            },
        )
    )
    wm = _extract_tool_json(
        _mcp_call(
            authed_client,
            pat_ro,
            "tools/call",
            {"name": "get_ingest_watermark", "arguments": {"source_key": "google_photos_moving"}},
        )
    )
    assert wm["cursor_value"] == "2026-12-19T18:00:00Z"


def test_one_click_dcr_creates_keys_on_approve(authed_client: TestClient) -> None:
    # 1. Discovery advertises registration_endpoint for 1-click setup
    meta = authed_client.get("/.well-known/oauth-authorization-server").json()
    assert meta["registration_endpoint"] == "http://127.0.0.1:8000/register"

    # 2. Client registers dynamically (unauthenticated, public PKCE client)
    reg = authed_client.post(
        "/register",
        json={
            "client_name": "Antigravity MCP",
            "redirect_uris": ["http://127.0.0.1:41999/oauth/callback"],
            "token_endpoint_auth_method": "none",
        },
    )
    assert reg.status_code == 201
    reg_json = reg.json()
    cid = reg_json["client_id"]
    assert cid.startswith("mm_dcr_")
    assert "client_secret" not in reg_json

    # 3. Before user clicks Approve: client is NOT shown in Settings and cannot use /token
    listed_before = authed_client.get("/api/settings/oauth-clients").json()["clients"]
    assert all(c["client_id"] != cid for c in listed_before)

    early_tok = authed_client.post(
        "/token",
        data={
            "grant_type": "authorization_code",
            "client_id": cid,
            "code": "fake",
            "redirect_uri": "http://127.0.0.1:41999/oauth/callback",
            "code_verifier": "v" * 48,
        },
    )
    assert early_tok.status_code == 401

    # 4. Popup opens /authorize -> CSP omits restrictive form-action so callback redirect works
    verifier = "b" * 64
    challenge = pkce_s256(verifier)
    redirect_uri = "http://127.0.0.1:41999/oauth/callback"

    popup = authed_client.get(
        "/authorize",
        params={
            "response_type": "code",
            "client_id": cid,
            "redirect_uri": redirect_uri,
            "code_challenge": challenge,
            "code_challenge_method": "S256",
            "state": "dcr-state-1",
        },
        follow_redirects=False,
    )
    assert popup.status_code == 200
    assert "Approve &amp; Connect" in popup.text
    assert "form-action" not in popup.headers.get("content-security-policy", "")

    # 5. User clicks Approve -> activates client and issues auth code
    approved = authed_client.post(
        "/authorize",
        data={
            "decision": "approve",
            "client_id": cid,
            "redirect_uri": redirect_uri,
            "code_challenge": challenge,
            "state": "dcr-state-1",
        },
        follow_redirects=False,
    )
    assert approved.status_code == 302
    code = parse_qs(urlsplit(approved.headers["location"]).query)["code"][0]

    # 6. Client exchanges code (no client_secret needed for public PKCE client) and calls /mcp
    tok = authed_client.post(
        "/token",
        data={
            "grant_type": "authorization_code",
            "client_id": cid,
            "code": code,
            "redirect_uri": redirect_uri,
            "code_verifier": verifier,
        },
    )
    assert tok.status_code == 200
    access = tok.json()["access_token"]
    assert _mcp_call(authed_client, access, "tools/list").status_code == 200

    # 7. Now appears in Settings -> Connected AI Apps, and Disconnect revokes its access
    listed_after = authed_client.get("/api/settings/oauth-clients").json()["clients"]
    match = [c for c in listed_after if c["client_id"] == cid]
    assert len(match) == 1
    assert match[0]["registration_source"] == "dcr"
    assert match[0]["active_grants"] >= 1

    rev = authed_client.delete(f"/api/settings/oauth-clients/{cid}")
    assert rev.status_code == 200
    assert _mcp_call(authed_client, access, "tools/list").status_code == 401


def test_mcp_apps_ui_resources_and_structured_outputs(authed_client: TestClient) -> None:
    pat = authed_client.post(
        "/api/settings/tokens",
        json={"name": "Apps Test PAT", "scopes": ["moving:read", "moving:write"]},
    ).json()["token"]

    # 1. initialize advertises io.modelcontextprotocol/ui extension capability
    init_resp = _mcp_call(
        authed_client,
        pat,
        "initialize",
        {
            "protocolVersion": "2025-11-25",
            "capabilities": {
                "extensions": {
                    "io.modelcontextprotocol/ui": {"mimeTypes": ["text/html;profile=mcp-app"]},
                }
            },
            "clientInfo": {"name": "test-host", "version": "1.0.0"},
        },
    )
    assert init_resp.status_code == 200
    init_result = init_resp.json()["result"]
    assert init_result["serverInfo"]["name"] == "boxes"
    assert init_result["serverInfo"]["title"] == "Boxes"
    icon_srcs = [ic["src"] for ic in init_result["serverInfo"].get("icons", [])]
    assert any(src.endswith("/icons/icon-512.png") for src in icon_srcs)
    assert any(src.endswith("/icon.svg") for src in icon_srcs)
    caps = init_result["capabilities"]
    assert "io.modelcontextprotocol/ui" in caps.get("extensions", {})

    # 2. tools/list binds get_box and search_inventory to their ui:// resources
    tools = {
        t["name"]: t
        for t in _mcp_call(authed_client, pat, "tools/list").json()["result"]["tools"]
    }
    assert tools["get_box"]["_meta"]["ui"]["resourceUri"] == "ui://moving/box-card.html"
    assert tools["get_box"]["_meta"]["ui/resourceUri"] == "ui://moving/box-card.html"
    assert tools["search_inventory"]["_meta"]["ui"]["resourceUri"] == "ui://moving/search-results.html"
    assert tools["search_inventory"]["_meta"]["ui/resourceUri"] == "ui://moving/search-results.html"

    # 3. resources/list exposes both ui:// HTML apps with MCP Apps MIME type
    res_list = _mcp_call(authed_client, pat, "resources/list").json()["result"]["resources"]
    by_uri = {r["uri"]: r for r in res_list}
    for uri in ("ui://moving/box-card.html", "ui://moving/search-results.html"):
        assert uri in by_uri
        assert by_uri[uri]["mimeType"] == "text/html;profile=mcp-app"
        assert by_uri[uri]["_meta"]["ui"]["prefersBorder"] is True

        # 4. resources/read returns self-contained HTML5 implementing the MCP Apps postMessage bridge
        read_resp = _mcp_call(authed_client, pat, "resources/read", {"uri": uri})
        assert read_resp.status_code == 200
        contents = read_resp.json()["result"]["contents"]
        assert len(contents) == 1
        assert contents[0]["mimeType"] == "text/html;profile=mcp-app"
        html = contents[0]["text"]
        assert html.startswith("<!doctype html>")
        assert "ui/initialize" in html
        assert "ui/notifications/initialized" in html
        assert "ui/notifications/tool-result" in html
        assert "tools/call" in html
        # No raw HTML injection sinks inside the MCP App views
        assert "innerHTML" not in html
        assert "outerHTML" not in html
        assert "insertAdjacentHTML" not in html

    # 5. Calling get_box and search_inventory returns both text content and structuredContent
    _mcp_call(
        authed_client,
        pat,
        "tools/call",
        {
            "name": "upsert_box",
            "arguments": {"box_number": 77, "title": "Camping Gear", "category_room": "Garage"},
        },
    )
    _mcp_call(
        authed_client,
        pat,
        "tools/call",
        {
            "name": "add_box_items",
            "arguments": {"box_ref": "77", "items": [{"name": "Camp stove", "color_details": "Green"}]},
        },
    )

    box_res = _mcp_call(
        authed_client,
        pat,
        "tools/call",
        {"name": "get_box", "arguments": {"box_ref": "77"}},
    ).json()["result"]
    assert box_res["structuredContent"]["box_number"] == 77
    assert box_res["structuredContent"]["url"].endswith("/b/77")
    assert json.loads(box_res["content"][0]["text"])["box_number"] == 77

    search_res = _mcp_call(
        authed_client,
        pat,
        "tools/call",
        {"name": "search_inventory", "arguments": {"query": "Camp stove"}},
    ).json()["result"]
    assert search_res["structuredContent"]["boxes"][0]["box_number"] == 77
    assert search_res["structuredContent"]["boxes"][0]["url"].endswith("/b/77")
    assert json.loads(search_res["content"][0]["text"])["boxes"][0]["box_number"] == 77


