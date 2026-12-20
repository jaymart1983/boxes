"""Stateless Streamable HTTP MCP server at /mcp (OAuth 2.1 + Personal Access Tokens).

Supports both Gemini / Claude (OAuth 2.1) and Antigravity / scripts (Personal Bearer Tokens).
Provides text/fuzzy search, visual inspection (inline photos + labeled contact sheets),
spatial storage-unit photo box tagging, and single-use pre-signed upload tickets.
"""

from __future__ import annotations

import base64
import contextvars
import json
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any
from urllib.parse import urlsplit

from mcp.server.apps import Apps
from mcp.server.mcpserver import MCPServer
from mcp.server.streamable_http_manager import StreamableHTTPSessionManager
from mcp.server.transport_security import TransportSecuritySettings
from mcp.types import Icon, ImageContent, TextContent
from psycopg.types.json import Jsonb
from starlette.responses import JSONResponse
from starlette.routing import Route
from starlette.types import Receive, Scope, Send

from moving import __version__
from moving.api import service
from moving.auth import oauth_config as cfg
from moving.auth.oauth_store import McpCaller, verify_bearer_token
from moving.config import Settings
from moving.db import Database
from moving.mcp.apps_ui import (
    BOX_CARD_URI,
    SEARCH_BOARD_URI,
    render_box_card_html,
    render_search_results_html,
)
from moving.media.processor import build_contact_sheet
from moving.media.storage import MediaStorage

MCP_INSTRUCTIONS = """Boxes is the central household database for moving boxes, storage locations, box contents, photos/videos, and donated/sold items. Users write or stick giant box numbers on boxes, capture photos or narrated walkthrough videos (uploaded via the Boxes PWA or Android Share → Boxes, where the server automatically watches videos, transcribes narration, and catalogs items), and use Gemini or Antigravity via MCP to search, inspect, and update them.

=== WORKFLOW 1: INGESTING NEW BOX PHOTOS, VIDEOS & DONATIONS ===
1. Videos and photos uploaded directly into Boxes are automatically watched, transcribed, and cataloged server-side; call analyze_media(media_id) to trigger or re-run analysis on any stored video/photo.
2. When reviewing photos from Google Photos:
   - Check get_ingest_watermark("google_photos_moving") to see where the last review stopped.
   - BOX PHOTOS: Read the giant box number (handwritten or printed). Call upsert_box(...) to create/update the box, and add_box_items(..., source="ai") with every visible item (include color_details and category).
   - STORAGE UNIT OVERVIEW PHOTOS: Attach with scope="location" and location_name=...; read all visible giant box numbers in the stack and call tag_boxes_in_location_photo(media_id, tags=[{box_number, position_hint}]) so each box records its shelf/stack spot (e.g. "bottom-left, under Box 19").
   - DONATED / SOLD / LOOSE PILES: Call record_disposition(...) or update_disposition(...) for existing snapped photos in list_dispositions().
3. SAVING MEDIA & RICH VISUAL NOTES:
   - Always include rich visual_notes describing EVERY visible object, color, fabric, and background item (even items not explicitly named) so future searches like "green tablecloth" succeed.
   - If your client can HTTP-upload raw files (e.g. Antigravity), call create_upload_ticket(...) and PUT the photo/video bytes to the returned single-use upload_url.
   - If your client cannot push raw binary bytes (e.g. Gemini), call attach_media_record(external_source="google_photos", external_id=..., external_url=..., transcript=..., visual_notes=...).
4. GOOGLE PHOTOS CLEANUP (IMPORTANT):
   - Once a moving photo or video has been processed and recorded in Boxes, add it to the dedicated Moving album in Google Photos AND archive it from the main Google Photos feed/timeline so box pictures and videos do not clutter the family's main Google Photos UI.
5. Call set_ingest_watermark("google_photos_moving", cursor_value=...) when done.

=== WORKFLOW 2: FINDING ITEMS ("Where did we pack X?") ===
1. Start with search_inventory(query) (fuzzy searches boxes, items, video transcripts, visual_notes, locations, and donated/sold records). Also check list_dispositions() in case the item was donated or sold.
2. If not listed in text (e.g. "green tablecloth"), call list_media(...) and get_contact_sheet(media_ids=...) to visually scan up to 9 labeled box photos or video keyframes in one image, then call get_photo(media_id, keyframe_id?) to zoom in on likely matches.
3. Reply with your best estimate, box number, storage location + position_hint, direct box_url, and the specific photo/video/timestamp where you spotted it. Offer to add the newly spotted item via add_box_items.

Call get_workflow_guide() anytime to retrieve this full operating guide."""


@dataclass(frozen=True)
class McpRequestContext:
    caller: McpCaller
    db: Database
    settings: Settings
    storage: MediaStorage


_ctx_var: contextvars.ContextVar[McpRequestContext | None] = contextvars.ContextVar(
    "moving_mcp_ctx", default=None
)


def _ctx(*, write: bool = False) -> McpRequestContext:
    ctx = _ctx_var.get()
    if ctx is None:
        raise RuntimeError("MCP request context missing")
    needed = cfg.SCOPE_WRITE if write else cfg.SCOPE_READ
    if not ctx.caller.has_scope(needed):
        raise PermissionError(f"Missing required scope: {needed}")
    return ctx


def _bearer_token(scope: Scope) -> str | None:
    for name, value in scope.get("headers", []):
        if name == b"authorization":
            text = value.decode("latin-1")
            if text[:7].lower() == "bearer ":
                tok = text[7:].strip()
                return tok or None
            return None
    return None


def _transport_security(public_origin: str) -> TransportSecuritySettings:
    parts = urlsplit(public_origin)
    allowed_hosts = [parts.netloc]
    if parts.hostname in {"127.0.0.1", "localhost"}:
        allowed_hosts.extend(["testserver", "localhost", "127.0.0.1"])
    return TransportSecuritySettings(
        enable_dns_rebinding_protection=True,
        allowed_hosts=allowed_hosts,
        allowed_origins=[cfg.issuer(public_origin)],
    )


def build_mcp_server(public_origin: str = "") -> MCPServer:
    origin = public_origin.rstrip("/")
    icons: list[Icon] | None = None
    if origin:
        icons = [
            Icon(src=f"{origin}/icons/icon-512.png", mime_type="image/png", sizes=["512x512"]),
            Icon(src=f"{origin}/icons/icon-192.png", mime_type="image/png", sizes=["192x192"]),
            Icon(src=f"{origin}/icon.svg", mime_type="image/svg+xml", sizes=["any"]),
        ]

    apps = Apps()
    apps.add_html_resource(
        BOX_CARD_URI,
        render_box_card_html(),
        name="moving_box_card",
        title="Box Inspector",
        description="Interactive card showing a box's number, location, items, inline photo/keyframe viewer, and quick updates.",
        prefers_border=True,
    )
    apps.add_html_resource(
        SEARCH_BOARD_URI,
        render_search_results_html(),
        name="moving_search_results",
        title="Boxes Search Board",
        description="Interactive search results across boxes, visual notes, transcripts, and donated/sold items with inline box inspection.",
        prefers_border=True,
    )

    @apps.tool(
        resource_uri=SEARCH_BOARD_URI,
        meta={"ui/resourceUri": SEARCH_BOARD_URI},
        structured_output=True,
    )
    def search_inventory(
        query: str,
        scope: str = "all",
        location_id: int | None = None,
        status: str | None = None,
        limit: int = 25,
    ) -> dict[str, Any]:
        """Full-text & fuzzy search across box numbers, items, video transcripts, visual notes, locations, and donated/sold logs."""
        ctx = _ctx(write=False)
        res = service.unified_search(
            ctx.db,
            query,
            scope=scope if scope in ("all", "boxes", "dispositions", "media") else "all",
            location_id=location_id,
            status_filter=status,
            limit=max(1, min(limit, 100)),
        )
        for box in res.get("boxes", []):
            ref = box.get("box_number") or box.get("short_code")
            if ref is not None:
                box["url"] = f"{ctx.settings.public_origin}/b/{ref}"
        return res

    @apps.tool(
        resource_uri=BOX_CARD_URI,
        meta={"ui/resourceUri": BOX_CARD_URI},
        structured_output=True,
    )
    def get_box(box_ref: str) -> dict[str, Any]:
        """Get full details for one box (by box number like '42', 'BOX-42', or tag short_code), including items, photos/videos, keyframes, and storage-unit wall photos."""
        ctx = _ctx(write=False)
        row = service.resolve_box_row(ctx.db, box_ref)
        if not row:
            return {"error": f"Box '{box_ref}' not found."}
        detail = service.get_box_detail(ctx.db, int(row["id"]))
        assert detail is not None
        detail["url"] = f"{ctx.settings.public_origin}/b/{detail['box_number'] or detail['short_code']}"
        return detail

    server = MCPServer(
        name="boxes",
        title="Boxes",
        description="Household moving & storage box tracker with QR labels, AI video cataloging, and visual search.",
        website_url=origin or None,
        icons=icons,
        instructions=MCP_INSTRUCTIONS,
        version=__version__,
        extensions=[apps],
    )

    # ---------------- READ & VISUAL DETECTIVE TOOLS ----------------

    @server.tool()
    def get_workflow_guide() -> dict[str, Any]:
        """Return the complete Boxes operating workflow for Gemini and Antigravity (ingestion, Google Photos album/archive cleanup, upload tickets, and visual search)."""
        ctx = _ctx(write=False)
        return {
            "app_origin": ctx.settings.public_origin,
            "instructions": MCP_INSTRUCTIONS,
            "ui_apps": {
                "search_inventory": SEARCH_BOARD_URI,
                "get_box": BOX_CARD_URI,
            },
            "google_photos_cleanup": {
                "add_to_album": True,
                "archive_from_main_feed": True,
                "reason": "Keep the household's main Google Photos timeline uncluttered by box photos and videos once ingested into Boxes.",
            },
            "ingestion_steps": [
                "Read watermark via get_ingest_watermark('google_photos_moving').",
                "For box photos/videos: read giant handwritten/printed box number or spoken number, call upsert_box + add_box_items(source='ai'), and save transcript + rich visual_notes via create_upload_ticket (HTTP PUT) or attach_media_record (external Google Photos ref).",
                "For storage-unit overview photos: save with scope='location', then call tag_boxes_in_location_photo with all visible giant box numbers and stack position hints.",
                "For donated/sold piles: call record_disposition or update_disposition on snapped photos.",
                "Add processed moving photos/videos to the Moving album in Google Photos and archive them from the main Google Photos thread.",
                "Advance watermark via set_ingest_watermark('google_photos_moving', ...).",
            ],
            "search_steps": [
                "Call search_inventory(query) and check list_dispositions() for donated/sold matches.",
                "If not explicitly listed in text, call list_media + get_contact_sheet (up to 9 labeled tiles) to visually scan box photos, storage walls, and video keyframes, then get_photo to zoom in.",
                "Return box number, location/position_hint, box_url, and the specific photo/video/timestamp.",
            ],
        }

    @server.tool()
    def list_boxes(
        status: str | None = None,
        location_id: int | None = None,
        category_room: str | None = None,
        limit: int = 100,
    ) -> dict[str, Any]:
        """List boxes with their box number, title, room, status, storage location, and item/media counts."""
        ctx = _ctx(write=False)
        clauses = ["b.status <> 'unassigned'"]
        params: list[Any] = []
        if status:
            clauses = ["b.status = %s"]
            params.append(status)
        if location_id is not None:
            clauses.append("b.location_id = %s")
            params.append(location_id)
        if category_room:
            clauses.append("lower(b.category_room) = lower(%s)")
            params.append(category_room.strip())
        params.append(max(1, min(limit, 300)))
        rows = ctx.db.fetch_all(
            f"""
            SELECT b.*,
                   (SELECT count(*) FROM box_item i WHERE i.box_id = b.id) AS item_count,
                   (SELECT count(*) FROM media_asset m WHERE m.box_id = b.id) AS media_count
            FROM box b
            WHERE {' AND '.join(clauses)}
            ORDER BY b.box_number ASC NULLS LAST
            LIMIT %s
            """,  # noqa: S608
            tuple(params),
        )
        paths = service.location_path_map(ctx.db)
        return {
            "boxes": [
                {
                    "id": int(r["id"]),
                    "box_number": r["box_number"],
                    "short_code": r["short_code"],
                    "url": f"{ctx.settings.public_origin}/b/{r['box_number'] or r['short_code']}",
                    "title": r["title"],
                    "category_room": r["category_room"],
                    "status": r["status"],
                    "location_id": r["location_id"],
                    "location_path": paths.get(int(r["location_id"]), "") if r["location_id"] else "",
                    "position_hint": r["position_hint"],
                    "item_count": int(r["item_count"]),
                    "media_count": int(r["media_count"]),
                }
                for r in rows
            ]
        }

    @server.tool()
    def list_locations() -> dict[str, Any]:
        """List storage facilities and zones with box counts and storage-unit overview photo counts."""
        ctx = _ctx(write=False)
        rows = ctx.db.fetch_all(
            """
            SELECT l.*,
                   (SELECT count(*) FROM box b WHERE b.location_id = l.id) AS box_count,
                   (SELECT count(*) FROM media_asset m WHERE m.location_id = l.id AND m.scope = 'location') AS photo_count
            FROM storage_location l
            ORDER BY l.sort_order ASC, l.name ASC
            """
        )
        paths = service.location_path_map(ctx.db)
        return {
            "locations": [
                {
                    "id": int(r["id"]),
                    "name": r["name"],
                    "parent_id": r["parent_id"],
                    "path": paths.get(int(r["id"]), r["name"]),
                    "description": r["description"],
                    "address": r.get("address", ""),
                    "phone": r.get("phone", ""),
                    "unit_number": r.get("unit_number", ""),
                    "gate_code": r.get("gate_code", ""),
                    "hours": r.get("hours", ""),
                    "website": r.get("website", ""),
                    "latitude": r.get("latitude"),
                    "longitude": r.get("longitude"),
                    "box_count": int(r["box_count"]),
                    "photo_count": int(r["photo_count"]),
                }
                for r in rows
            ]
        }

    @server.tool()
    def get_location(location_id: int) -> dict[str, Any]:
        """Get a storage location (including address, phone, unit number, gate code, hours), boxes placed there, and wide storage-unit overview photos."""
        ctx = _ctx(write=False)
        loc = ctx.db.fetch_one("SELECT * FROM storage_location WHERE id = %s", (location_id,))
        if not loc:
            return {"error": f"Location {location_id} not found."}
        paths = service.location_path_map(ctx.db)
        boxes = ctx.db.fetch_all(
            "SELECT id, box_number, short_code, title, status, position_hint FROM box WHERE location_id = %s ORDER BY box_number ASC NULLS LAST",
            (location_id,),
        )
        media_rows = ctx.db.fetch_all(
            "SELECT * FROM media_asset WHERE location_id = %s AND scope = 'location' ORDER BY created_at DESC",
            (location_id,),
        )
        photos = []
        for m in media_rows:
            item = service.format_media_row(m)
            tags = ctx.db.fetch_all(
                """
                SELECT t.box_id, t.position_hint, t.detected_label, b.box_number
                FROM location_photo_box_tag t
                JOIN box b ON b.id = t.box_id
                WHERE t.media_id = %s
                """,
                (m["id"],),
            )
            item["box_tags"] = [dict(t) for t in tags]
            photos.append(item)
        return {
            "id": int(loc["id"]),
            "name": loc["name"],
            "path": paths.get(int(loc["id"]), loc["name"]),
            "description": loc["description"],
            "address": loc.get("address", ""),
            "phone": loc.get("phone", ""),
            "unit_number": loc.get("unit_number", ""),
            "gate_code": loc.get("gate_code", ""),
            "hours": loc.get("hours", ""),
            "website": loc.get("website", ""),
            "latitude": loc.get("latitude"),
            "longitude": loc.get("longitude"),
            "boxes": [dict(b) for b in boxes],
            "overview_photos": photos,
        }

    @server.tool()
    def list_dispositions(disposition: str | None = None, limit: int = 100) -> dict[str, Any]:
        """List donated, sold, trashed, loose, or with-us items (not packed in a numbered box)."""
        ctx = _ctx(write=False)
        if disposition:
            rows = ctx.db.fetch_all(
                "SELECT * FROM disposition_item WHERE disposition = %s ORDER BY occurred_at DESC LIMIT %s",
                (disposition, max(1, min(limit, 300))),
            )
        else:
            rows = ctx.db.fetch_all(
                "SELECT * FROM disposition_item ORDER BY occurred_at DESC LIMIT %s",
                (max(1, min(limit, 300)),),
            )
        ids = [int(r["id"]) for r in rows]
        media_map: dict[int, list[int]] = {did: [] for did in ids}
        if ids:
            for m in ctx.db.fetch_all(
                "SELECT id, disposition_id FROM media_asset WHERE disposition_id = ANY(%s) ORDER BY created_at DESC",
                (ids,),
            ):
                media_map[int(m["disposition_id"])].append(int(m["id"]))
        paths = service.location_path_map(ctx.db)
        return {
            "dispositions": [
                {
                    "id": int(r["id"]),
                    "name": r["name"],
                    "disposition": r["disposition"],
                    "color_details": r["color_details"],
                    "recipient_or_buyer": r["recipient_or_buyer"],
                    "location_path": paths.get(int(r["location_id"]), "") if r["location_id"] else "",
                    "notes": r["notes"],
                    "occurred_at": r["occurred_at"].isoformat(),
                    "media_ids": media_map.get(int(r["id"]), []),
                }
                for r in rows
            ]
        }

    @server.tool()
    def list_media(
        scope: str | None = None,
        box_ref: str | None = None,
        location_id: int | None = None,
        media_kind: str | None = None,
        limit: int = 40,
    ) -> dict[str, Any]:
        """List photos and videos (including video keyframe IDs) filtered by scope ('box', 'location', 'disposition', 'inbox'), box_ref, or location_id."""
        ctx = _ctx(write=False)
        clauses = ["1=1"]
        params: list[Any] = []
        if scope:
            clauses.append("m.scope = %s")
            params.append(scope)
        if box_ref:
            box = service.resolve_box_row(ctx.db, box_ref)
            if not box:
                return {"media": []}
            clauses.append("m.box_id = %s")
            params.append(int(box["id"]))
        if location_id is not None:
            clauses.append("m.location_id = %s")
            params.append(location_id)
        if media_kind:
            clauses.append("m.media_kind = %s")
            params.append(media_kind)
        params.append(max(1, min(limit, 150)))

        rows = ctx.db.fetch_all(
            f"""
            SELECT m.*, b.box_number, b.short_code
            FROM media_asset m
            LEFT JOIN box b ON b.id = m.box_id
            WHERE {' AND '.join(clauses)}
            ORDER BY m.created_at DESC, m.id DESC
            LIMIT %s
            """,  # noqa: S608
            tuple(params),
        )
        ids = [int(r["id"]) for r in rows]
        kf_map: dict[int, list[dict[str, Any]]] = {mid: [] for mid in ids}
        if ids:
            for kf in ctx.db.fetch_all(
                "SELECT * FROM media_keyframe WHERE media_id = ANY(%s) ORDER BY frame_index ASC",
                (ids,),
            ):
                kf_map[int(kf["media_id"])].append(kf)

        out = []
        for r in rows:
            item = service.format_media_row(r, kf_map.get(int(r["id"]), []))
            item["box_number"] = r["box_number"]
            out.append(item)
        return {"media": out}

    @server.tool()
    def get_photo(
        media_id: int,
        keyframe_id: int | None = None,
        size: str = "medium",
    ) -> list[TextContent | ImageContent]:
        """Return a photo or video keyframe as inline ImageContent plus metadata, transcript, and visual notes."""
        ctx = _ctx(write=False)
        media = ctx.db.fetch_one(
            """
            SELECT m.*, b.box_number, b.short_code, l.name AS location_name
            FROM media_asset m
            LEFT JOIN box b ON b.id = m.box_id
            LEFT JOIN storage_location l ON l.id = m.location_id
            WHERE m.id = %s
            """,
            (media_id,),
        )
        if not media:
            return [TextContent(type="text", text=json.dumps({"error": f"Media {media_id} not found."}))]

        rel_path: str | None = None
        kf_meta: dict[str, Any] | None = None
        if keyframe_id is not None:
            kf = ctx.db.fetch_one(
                "SELECT * FROM media_keyframe WHERE id = %s AND media_id = %s",
                (keyframe_id, media_id),
            )
            if not kf:
                return [TextContent(type="text", text=json.dumps({"error": f"Keyframe {keyframe_id} not found."}))]
            rel_path = kf["thumb_path"] if size == "thumb" else kf["rel_path"]
            kf_meta = {
                "keyframe_id": int(kf["id"]),
                "timestamp_sec": float(kf["timestamp_sec"]),
                "visual_notes": kf["visual_notes"],
            }
        else:
            if size == "full" and media["media_kind"] == "photo":
                rel_path = media["rel_path"] or media["medium_path"]
            elif size == "thumb":
                rel_path = media["thumb_path"] or media["medium_path"]
            else:
                rel_path = media["medium_path"] or media["thumb_path"] or (
                    media["rel_path"] if media["media_kind"] == "photo" else None
                )

        meta = {
            "media_id": int(media["id"]),
            "media_kind": media["media_kind"],
            "scope": media["scope"],
            "box_number": media["box_number"],
            "box_url": f"{ctx.settings.public_origin}/b/{media['box_number'] or media['short_code']}"
            if media["box_id"]
            else None,
            "location_name": media["location_name"],
            "caption": media["caption"],
            "transcript": media["transcript"],
            "visual_notes": media["visual_notes"],
            "external_source": media["external_source"],
            "external_url": media["external_url"],
            "keyframe": kf_meta,
        }
        out: list[TextContent | ImageContent] = [TextContent(type="text", text=json.dumps(meta))]
        if rel_path:
            try:
                full = ctx.storage.resolve_rel(rel_path)
                if full.is_file():
                    raw = full.read_bytes()
                    mime = "image/jpeg"
                    if full.suffix.lower() == ".png":
                        mime = "image/png"
                    elif full.suffix.lower() == ".webp":
                        mime = "image/webp"
                    out.append(
                        ImageContent(
                            type="image",
                            data=base64.b64encode(raw).decode("ascii"),
                            mimeType=mime,
                        )
                    )
            except ValueError:
                pass
        return out

    @server.tool()
    def get_contact_sheet(
        media_ids: list[int] | None = None,
        keyframe_ids: list[int] | None = None,
    ) -> list[TextContent | ImageContent]:
        """Stitch up to 9 labeled photos or video keyframes into a single contact sheet image for rapid visual scanning."""
        ctx = _ctx(write=False)
        tiles: list[tuple[Path, str]] = []
        included: list[dict[str, Any]] = []

        for mid in (media_ids or [])[:9]:
            m = ctx.db.fetch_one(
                """
                SELECT m.id, m.scope, m.media_kind, m.medium_path, m.thumb_path, m.rel_path,
                       b.box_number, l.name AS location_name
                FROM media_asset m
                LEFT JOIN box b ON b.id = m.box_id
                LEFT JOIN storage_location l ON l.id = m.location_id
                WHERE m.id = %s
                """,
                (mid,),
            )
            if not m:
                continue
            rel = m["medium_path"] or m["thumb_path"] or (m["rel_path"] if m["media_kind"] == "photo" else None)
            if not rel:
                continue
            path = ctx.storage.resolve_rel(rel)
            if not path.is_file():
                continue
            if m["box_number"] is not None:
                label = f"BOX {m['box_number']} (M#{m['id']})"
            elif m["location_name"]:
                label = f"{str(m['location_name'])[:18]} (M#{m['id']})"
            else:
                label = f"{str(m['scope']).upper()} (M#{m['id']})"
            tiles.append((path, label))
            included.append({"media_id": int(m["id"]), "label": label})

        remaining = 9 - len(tiles)
        for kfid in (keyframe_ids or [])[:remaining]:
            kf = ctx.db.fetch_one(
                """
                SELECT k.id, k.media_id, k.timestamp_sec, k.rel_path, k.thumb_path, b.box_number
                FROM media_keyframe k
                JOIN media_asset m ON m.id = k.media_id
                LEFT JOIN box b ON b.id = m.box_id
                WHERE k.id = %s
                """,
                (kfid,),
            )
            if not kf:
                continue
            path = ctx.storage.resolve_rel(kf["rel_path"] or kf["thumb_path"])
            if not path.is_file():
                continue
            prefix = f"BOX {kf['box_number']}" if kf["box_number"] is not None else f"VID#{kf['media_id']}"
            label = f"{prefix} @{float(kf['timestamp_sec']):.1f}s (KF#{kf['id']})"
            tiles.append((path, label))
            included.append({"keyframe_id": int(kf["id"]), "media_id": int(kf["media_id"]), "label": label})

        if not tiles:
            return [TextContent(type="text", text=json.dumps({"error": "No local images found for contact sheet."}))]

        jpeg_bytes = build_contact_sheet(tiles)
        return [
            TextContent(type="text", text=json.dumps({"tile_count": len(tiles), "tiles": included})),
            ImageContent(
                type="image",
                data=base64.b64encode(jpeg_bytes).decode("ascii"),
                mimeType="image/jpeg",
            ),
        ]

    # ---------------- WRITE & INGESTION TOOLS ----------------

    @server.tool()
    def upsert_box(
        box_number: int | None = None,
        short_code: str | None = None,
        title: str | None = None,
        category_room: str | None = None,
        status: str | None = None,
        location_name: str | None = None,
        position_hint: str | None = None,
        notes: str | None = None,
        is_fragile: bool | None = None,
        is_priority: bool | None = None,
    ) -> dict[str, Any]:
        """Create or update a box by box_number or short_code (idempotent for automated ingestion)."""
        ctx = _ctx(write=True)
        row = service.upsert_box_record(
            ctx.db,
            box_number=box_number,
            short_code=short_code,
            title=title,
            category_room=category_room,
            status=status,
            is_fragile=is_fragile,
            is_priority=is_priority,
            location_name=location_name,
            position_hint=position_hint,
            notes=notes,
            user_id=ctx.caller.user_id,
        )
        ctx.db.audit("mcp", ctx.caller.client_id, "mcp.upsert_box", {"box_id": int(row["id"])})
        detail = service.get_box_detail(ctx.db, int(row["id"]))
        assert detail is not None
        detail["url"] = f"{ctx.settings.public_origin}/b/{detail['box_number'] or detail['short_code']}"
        return detail

    @server.tool()
    def add_box_items(
        box_ref: str,
        items: list[dict[str, Any]],
        source: str = "ai",
    ) -> dict[str, Any]:
        """Add structured items to a box (each item: {name, quantity?, color_details?, category?, notes?, confidence?})."""
        ctx = _ctx(write=True)
        box = service.resolve_box_row(ctx.db, box_ref)
        if not box:
            num = service.parse_box_number_hint(box_ref)
            if num is None:
                return {"error": f"Box '{box_ref}' not found."}
            box = service.upsert_box_record(ctx.db, box_number=num, user_id=ctx.caller.user_id)
        added = service.add_items_to_box(ctx.db, int(box["id"]), items, default_source=source)
        return {
            "box_id": int(box["id"]),
            "box_number": box["box_number"],
            "added_count": len(added),
            "added_items": [{"id": int(r["id"]), "name": r["name"]} for r in added],
        }

    @server.tool()
    def record_disposition(
        name: str,
        disposition: str,
        color_details: str = "",
        location_name: str | None = None,
        recipient_or_buyer: str = "",
        price_cents: int | None = None,
        notes: str = "",
    ) -> dict[str, Any]:
        """Record a non-box item as 'donated', 'sold', 'trashed', 'loose', or 'with_us'."""
        ctx = _ctx(write=True)
        if disposition not in service.VALID_DISPOSITIONS:
            return {"error": f"disposition must be one of {sorted(service.VALID_DISPOSITIONS)}"}
        loc_id = None
        if location_name and location_name.strip():
            loc = service.resolve_or_create_location(ctx.db, location_name.strip())
            loc_id = int(loc["id"])
        row = ctx.db.fetch_one(
            """
            INSERT INTO disposition_item (
                name, disposition, location_id, color_details, recipient_or_buyer,
                price_cents, notes, source, created_by_user_id
            )
            VALUES (%s, %s, %s, %s, %s, %s, %s, 'ai', %s)
            RETURNING *
            """,
            (
                name.strip(),
                disposition,
                loc_id,
                color_details.strip(),
                recipient_or_buyer.strip(),
                price_cents,
                notes.strip(),
                ctx.caller.user_id,
            ),
        )
        assert row is not None
        return {
            "id": int(row["id"]),
            "name": row["name"],
            "disposition": row["disposition"],
            "occurred_at": row["occurred_at"].isoformat(),
        }

    @server.tool()
    def update_disposition(
        disposition_id: int,
        name: str | None = None,
        disposition: str | None = None,
        color_details: str | None = None,
        recipient_or_buyer: str | None = None,
        notes: str | None = None,
    ) -> dict[str, Any]:
        """Update an existing picture-captured donated/sold/loose record after visually inspecting its photos."""
        ctx = _ctx(write=True)
        existing = ctx.db.fetch_one("SELECT * FROM disposition_item WHERE id = %s", (disposition_id,))
        if not existing:
            return {"error": f"Disposition {disposition_id} not found."}
        if disposition is not None and disposition not in service.VALID_DISPOSITIONS:
            return {"error": f"disposition must be one of {sorted(service.VALID_DISPOSITIONS)}"}
        updated = ctx.db.fetch_one(
            """
            UPDATE disposition_item
            SET name = %s, disposition = %s, color_details = %s,
                recipient_or_buyer = %s, notes = %s, source = 'ai', updated_at = %s
            WHERE id = %s
            RETURNING id, name, disposition, color_details, recipient_or_buyer, notes
            """,
            (
                name.strip() if name is not None else existing["name"],
                disposition if disposition is not None else existing["disposition"],
                color_details.strip() if color_details is not None else existing["color_details"],
                recipient_or_buyer.strip() if recipient_or_buyer is not None else existing["recipient_or_buyer"],
                notes.strip() if notes is not None else existing["notes"],
                datetime.now(UTC),
                disposition_id,
            ),
        )
        assert updated is not None
        return dict(updated)

    @server.tool()
    def tag_boxes_in_location_photo(
        media_id: int,
        tags: list[dict[str, Any]],
        update_box_location: bool = True,
    ) -> dict[str, Any]:
        """Tag giant visible box numbers spotted in a storage-unit overview photo ({box_number, position_hint?, detected_label?}) and update each box's location."""
        ctx = _ctx(write=True)
        tagged = service.tag_boxes_in_location_photo(
            ctx.db,
            media_id,
            tags,
            update_box_location=update_box_location,
        )
        return {"media_id": media_id, "tagged_boxes": tagged}

    @server.tool()
    def create_upload_ticket(
        target_scope: str = "inbox",
        media_kind: str = "photo",
        box_ref: str | None = None,
        location_name: str | None = None,
        disposition_id: int | None = None,
        expected_filename: str = "",
        caption: str = "",
        transcript: str = "",
        visual_notes: str = "",
        external_source: str | None = None,
        external_id: str | None = None,
        external_url: str | None = None,
    ) -> dict[str, Any]:
        """Mint a 15-minute single-use upload URL bound to target metadata so an uploader (e.g. Antigravity or script) can PUT/POST raw photo/video bytes directly."""
        ctx = _ctx(write=True)
        box_id = None
        if box_ref and box_ref.strip():
            box = service.resolve_box_row(ctx.db, box_ref.strip())
            if not box:
                num = service.parse_box_number_hint(box_ref.strip())
                if num is not None:
                    box = service.upsert_box_record(ctx.db, box_number=num, user_id=ctx.caller.user_id)
            if box:
                box_id = int(box["id"])
                if target_scope == "inbox":
                    target_scope = "box"

        loc_id = None
        if location_name and location_name.strip():
            loc = service.resolve_or_create_location(ctx.db, location_name.strip())
            loc_id = int(loc["id"])

        ticket = service.create_upload_ticket_record(
            ctx.db,
            ctx.settings,
            target_scope=target_scope,
            media_kind=media_kind,
            box_id=box_id,
            location_id=loc_id,
            disposition_id=disposition_id,
            expected_filename=expected_filename,
            caption=caption,
            transcript=transcript,
            visual_notes=visual_notes,
            external_source=external_source,
            external_id=external_id,
            external_url=external_url,
            user_id=ctx.caller.user_id,
        )
        ctx.db.audit("mcp", ctx.caller.client_id, "mcp.create_upload_ticket", {"ticket_id": ticket["ticket_id"]})
        return ticket

    @server.tool()
    def attach_media_record(
        external_source: str,
        external_id: str,
        media_kind: str = "photo",
        scope: str = "inbox",
        box_ref: str | None = None,
        location_name: str | None = None,
        disposition_id: int | None = None,
        external_url: str = "",
        caption: str = "",
        transcript: str = "",
        visual_notes: str = "",
    ) -> dict[str, Any]:
        """Attach an external photo/video reference (e.g. Google Photos) with transcript and rich visual notes, deduped by (external_source, external_id)."""
        ctx = _ctx(write=True)
        box_id = None
        if box_ref and box_ref.strip():
            box = service.resolve_box_row(ctx.db, box_ref.strip())
            if not box:
                num = service.parse_box_number_hint(box_ref.strip())
                if num is not None:
                    box = service.upsert_box_record(ctx.db, box_number=num, user_id=ctx.caller.user_id)
            if box:
                box_id = int(box["id"])
                if scope == "inbox":
                    scope = "box"

        loc_id = None
        if location_name and location_name.strip():
            loc = service.resolve_or_create_location(ctx.db, location_name.strip())
            loc_id = int(loc["id"])

        return service.attach_external_media(
            ctx.db,
            media_kind=media_kind,
            scope=scope,
            external_source=external_source,
            external_id=external_id,
            external_url=external_url,
            box_id=box_id,
            location_id=loc_id,
            disposition_id=disposition_id,
            caption=caption,
            transcript=transcript,
            visual_notes=visual_notes,
            user_id=ctx.caller.user_id,
        )

    @server.tool()
    def get_ingest_watermark(source_key: str) -> dict[str, Any]:
        """Read the saved cursor/watermark for a scheduled ingestion job (e.g. 'google_photos_moving')."""
        ctx = _ctx(write=False)
        row = ctx.db.fetch_one("SELECT * FROM ingest_watermark WHERE source_key = %s", (source_key,))
        if not row:
            return {"source_key": source_key, "cursor_value": None, "metadata": {}}
        return {
            "source_key": row["source_key"],
            "cursor_value": row["cursor_value"],
            "metadata": row["metadata"] or {},
            "updated_at": row["updated_at"].isoformat(),
        }

    @server.tool()
    def set_ingest_watermark(
        source_key: str,
        cursor_value: str,
        metadata: dict[str, Any] | None = None,
    ) -> dict[str, Any]:
        """Update the cursor/watermark for a scheduled ingestion job."""
        ctx = _ctx(write=True)
        now = datetime.now(UTC)
        row = ctx.db.fetch_one(
            """
            INSERT INTO ingest_watermark (source_key, cursor_value, metadata, updated_at)
            VALUES (%s, %s, %s, %s)
            ON CONFLICT (source_key) DO UPDATE
            SET cursor_value = EXCLUDED.cursor_value,
                metadata = EXCLUDED.metadata,
                updated_at = EXCLUDED.updated_at
            RETURNING *
            """,
            (source_key, cursor_value, Jsonb(metadata or {}), now),
        )
        assert row is not None
        return {
            "source_key": row["source_key"],
            "cursor_value": row["cursor_value"],
            "metadata": row["metadata"] or {},
            "updated_at": row["updated_at"].isoformat(),
        }

    @server.tool()
    def analyze_media(media_id: int) -> dict[str, Any]:
        """Run server-side Gemini multimodal analysis on a stored video or photo (watches full video + listens to audio narration, reads box numbers, catalogs items, and saves transcript + visual notes)."""
        ctx = _ctx(write=True)
        if not ctx.settings.ai_enabled:
            return {"error": "Server-side AI analysis is not enabled (GEMINI_API_KEY not configured)."}
        from moving.media.analyzer import AnalysisError, analyze_media_asset

        try:
            updated = analyze_media_asset(
                ctx.db,
                ctx.storage,
                ctx.settings,
                media_id,
                user_id=ctx.caller.user_id,
            )
            return {"ok": True, "media": updated}
        except AnalysisError as exc:
            return {"error": str(exc)}

    return server


class McpEndpoint:
    """ASGI endpoint guarding /mcp with OAuth 2.1 + Personal Access Tokens."""

    def __init__(self) -> None:
        self.session_manager: StreamableHTTPSessionManager | None = None
        self.server: MCPServer | None = None

    @asynccontextmanager
    async def running(self, public_origin: str) -> AsyncIterator[None]:
        server = build_mcp_server(public_origin)
        server.streamable_http_app(
            streamable_http_path=cfg.MCP_PATH,
            json_response=True,
            stateless_http=True,
            transport_security=_transport_security(public_origin),
            host=urlsplit(public_origin).hostname or "127.0.0.1",
        )
        manager = server.session_manager
        async with manager.run():
            self.session_manager = manager
            self.server = server
            try:
                yield
            finally:
                self.session_manager = None
                self.server = None

    def route(self) -> Route:
        return Route(cfg.MCP_PATH, endpoint=self, methods=["GET", "POST", "DELETE"])

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        app = scope.get("app")
        settings: Settings | None = getattr(app.state, "settings", None) if app else None
        db: Database | None = getattr(app.state, "db", None) if app else None
        storage: MediaStorage | None = getattr(app.state, "media_storage", None) if app else None
        manager = self.session_manager
        if settings is None or db is None or storage is None or manager is None:
            await JSONResponse({"error": "Server not ready"}, status_code=503)(scope, receive, send)
            return

        token = _bearer_token(scope)
        caller = verify_bearer_token(db, settings, token) if token else None
        if caller is None:
            meta_url = cfg.resource_metadata_url(settings.public_origin)
            err = "invalid_token" if token else "unauthorized"
            challenge = f'Bearer resource_metadata="{meta_url}", scope="moving:read moving:write"'
            if token:
                challenge += ', error="invalid_token"'
            resp = JSONResponse(
                {"error": err, "error_description": "Valid Bearer token required."},
                status_code=401,
                headers={"WWW-Authenticate": challenge, "Cache-Control": "no-store"},
            )
            await resp(scope, receive, send)
            return

        tok = _ctx_var.set(McpRequestContext(caller=caller, db=db, settings=settings, storage=storage))
        try:
            await manager.handle_request(scope, receive, send)
        finally:
            _ctx_var.reset(tok)
