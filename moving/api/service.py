"""Shared inventory, media, spatial-tagging, upload-ticket, and search service functions.

Used by both REST API routes and MCP tools so behavior stays identical.
"""

from __future__ import annotations

import re
import tempfile
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from moving.auth.crypto import keyed_hash, mint_short_code, mint_token
from moving.config import Settings
from moving.db import Database
from moving.media.processor import process_photo_bytes, process_video_file
from moving.media.storage import MediaStorage

UPLOAD_TICKET_CTX = "moving.upload_ticket.v1"
UPLOAD_TICKET_PREFIX = "mm_up_"
UPLOAD_TICKET_TTL = timedelta(minutes=15)

VALID_BOX_STATUSES = frozenset({"unassigned", "packing", "sealed", "in_storage", "moved", "unpacked"})
VALID_DISPOSITIONS = frozenset({"donated", "sold", "trashed", "loose", "with_us"})
VALID_SCOPES = frozenset({"box", "location", "disposition", "inbox"})


def next_box_number(db: Database) -> int:
    row = db.fetch_one("SELECT COALESCE(MAX(box_number), 0) + 1 AS next_num FROM box")
    return int(row["next_num"]) if row else 1


def unique_short_code(db: Database) -> str:
    for _ in range(12):
        code = mint_short_code(6)
        if not db.fetch_one("SELECT 1 FROM box WHERE short_code = %s", (code,)):
            return code
    return mint_short_code(8)


def parse_box_number_hint(ref: str) -> int | None:
    cleaned = ref.strip().upper()
    m = re.fullmatch(r"(?:BOX[-#\s]*)?0*(\d+)", cleaned)
    if not m:
        return None
    val = int(m.group(1))
    return val if val > 0 else None


def resolve_box_row(db: Database, ref: str | int) -> dict[str, Any] | None:
    """Resolve a box by box_number (e.g. '42', 'BOX-42'), short_code ('A7K2M9'), or internal id."""
    if isinstance(ref, int):
        row = db.fetch_one("SELECT * FROM box WHERE box_number = %s", (ref,))
        if row:
            return row
        return db.fetch_one("SELECT * FROM box WHERE id = %s", (ref,))

    text = str(ref).strip()
    if not text:
        return None

    # Exact short_code match first (case-insensitive)
    by_code = db.fetch_one("SELECT * FROM box WHERE upper(short_code) = upper(%s)", (text,))
    if by_code:
        return by_code

    num = parse_box_number_hint(text)
    if num is not None:
        by_num = db.fetch_one("SELECT * FROM box WHERE box_number = %s", (num,))
        if by_num:
            return by_num
        return db.fetch_one("SELECT * FROM box WHERE id = %s", (num,))

    return None


def resolve_or_create_location(db: Database, name: str, *, parent_id: int | None = None) -> dict[str, Any]:
    clean = name.strip()
    existing = db.fetch_one(
        "SELECT * FROM storage_location WHERE lower(name) = lower(%s) AND parent_id IS NOT DISTINCT FROM %s",
        (clean, parent_id),
    )
    if existing:
        return existing
    created = db.fetch_one(
        """
        INSERT INTO storage_location (name, parent_id)
        VALUES (%s, %s)
        RETURNING *
        """,
        (clean, parent_id),
    )
    assert created is not None
    return created


def location_path_map(db: Database) -> dict[int, str]:
    rows = db.fetch_all("SELECT id, name, parent_id FROM storage_location")
    by_id = {int(r["id"]): r for r in rows}
    cache: dict[int, str] = {}

    def build(loc_id: int, depth: int = 0) -> str:
        if loc_id in cache:
            return cache[loc_id]
        if depth > 8 or loc_id not in by_id:
            return ""
        row = by_id[loc_id]
        parent_id = row["parent_id"]
        if parent_id and int(parent_id) in by_id:
            full = f"{build(int(parent_id), depth + 1)} › {row['name']}"
        else:
            full = str(row["name"])
        cache[loc_id] = full
        return full

    for lid in by_id:
        build(lid)
    return cache


def format_media_row(row: dict[str, Any], keyframes: list[dict[str, Any]] | None = None) -> dict[str, Any]:
    media_id = int(row["id"])
    is_local = row["storage_mode"] == "local"
    item: dict[str, Any] = {
        "id": media_id,
        "media_kind": row["media_kind"],
        "scope": row["scope"],
        "box_id": row["box_id"],
        "location_id": row["location_id"],
        "disposition_id": row["disposition_id"],
        "storage_mode": row["storage_mode"],
        "mime_type": row["mime_type"],
        "byte_size": int(row["byte_size"] or 0),
        "duration_sec": row["duration_sec"],
        "width": row["width"],
        "height": row["height"],
        "external_source": row["external_source"],
        "external_id": row["external_id"],
        "external_url": row["external_url"],
        "caption": row["caption"],
        "transcript": row["transcript"],
        "visual_notes": row["visual_notes"],
        "ai_status": row.get("ai_status") or "none",
        "ai_summary": row.get("ai_summary") or "",
        "ai_error": row.get("ai_error") or "",
        "ai_analyzed_at": row["ai_analyzed_at"].isoformat() if row.get("ai_analyzed_at") else None,
        "captured_at": row["captured_at"].isoformat() if row.get("captured_at") else None,
        "created_at": row["created_at"].isoformat() if row.get("created_at") else None,
        "file_url": f"/api/media/{media_id}/file" if is_local and row.get("rel_path") else None,
        "medium_url": f"/api/media/{media_id}/medium" if is_local and row.get("medium_path") else None,
        "thumb_url": f"/api/media/{media_id}/thumb" if is_local and row.get("thumb_path") else None,
    }
    if keyframes is not None:
        item["keyframes"] = [
            {
                "id": int(kf["id"]),
                "frame_index": int(kf["frame_index"]),
                "timestamp_sec": float(kf["timestamp_sec"]),
                "visual_notes": kf["visual_notes"],
                "image_url": f"/api/media/{media_id}/keyframes/{int(kf['id'])}",
                "thumb_url": f"/api/media/{media_id}/keyframes/{int(kf['id'])}/thumb",
            }
            for kf in keyframes
        ]
    return item


def get_box_detail(db: Database, box_id: int) -> dict[str, Any] | None:
    box = db.fetch_one("SELECT * FROM box WHERE id = %s", (box_id,))
    if not box:
        return None
    loc_paths = location_path_map(db)
    items = db.fetch_all(
        "SELECT * FROM box_item WHERE box_id = %s ORDER BY id ASC",
        (box_id,),
    )
    media_rows = db.fetch_all(
        "SELECT * FROM media_asset WHERE box_id = %s ORDER BY created_at DESC, id DESC",
        (box_id,),
    )
    media_ids = [int(m["id"]) for m in media_rows]
    kf_by_media: dict[int, list[dict[str, Any]]] = {mid: [] for mid in media_ids}
    if media_ids:
        kfs = db.fetch_all(
            "SELECT * FROM media_keyframe WHERE media_id = ANY(%s) ORDER BY frame_index ASC",
            (media_ids,),
        )
        for kf in kfs:
            kf_by_media[int(kf["media_id"])].append(kf)

    # Storage-unit overview photos where this box's giant number was spotted
    spotted_rows = db.fetch_all(
        """
        SELECT
            t.id AS tag_id,
            t.position_hint AS tag_position_hint,
            t.detected_label,
            m.*
        FROM location_photo_box_tag t
        JOIN media_asset m ON m.id = t.media_id
        WHERE t.box_id = %s
        ORDER BY m.created_at DESC, m.id DESC
        """,
        (box_id,),
    )
    spotted_photos = [
        {
            "tag_id": int(r["tag_id"]),
            "position_hint": r["tag_position_hint"],
            "detected_label": r["detected_label"],
            "location_path": loc_paths.get(int(r["location_id"]), "") if r["location_id"] else "",
            "media": format_media_row(r),
        }
        for r in spotted_rows
    ]

    loc_id = int(box["location_id"]) if box["location_id"] is not None else None
    return {
        "id": int(box["id"]),
        "box_number": box["box_number"],
        "short_code": box["short_code"],
        "title": box["title"],
        "category_room": box["category_room"],
        "status": box["status"],
        "is_fragile": bool(box["is_fragile"]),
        "is_priority": bool(box["is_priority"]),
        "location_id": loc_id,
        "location_path": loc_paths.get(loc_id, "") if loc_id is not None else "",
        "position_hint": box["position_hint"],
        "notes": box["notes"],
        "created_at": box["created_at"].isoformat(),
        "updated_at": box["updated_at"].isoformat(),
        "items": [
            {
                "id": int(it["id"]),
                "name": it["name"],
                "quantity": int(it["quantity"]),
                "color_details": it["color_details"],
                "category": it["category"],
                "notes": it["notes"],
                "source": it["source"],
                "confidence": it["confidence"],
            }
            for it in items
        ],
        "media": [format_media_row(m, kf_by_media.get(int(m["id"]), [])) for m in media_rows],
        "spotted_in_location_photos": spotted_photos,
    }


def upsert_box_record(
    db: Database,
    *,
    box_number: int | None = None,
    short_code: str | None = None,
    title: str | None = None,
    category_room: str | None = None,
    status: str | None = None,
    is_fragile: bool | None = None,
    is_priority: bool | None = None,
    location_id: int | None = None,
    location_name: str | None = None,
    position_hint: str | None = None,
    notes: str | None = None,
    user_id: int | None = None,
) -> dict[str, Any]:
    if status is not None and status not in VALID_BOX_STATUSES:
        raise ValueError(f"Invalid status: {status}")

    resolved_loc_id = location_id
    if resolved_loc_id is None and location_name and location_name.strip():
        loc = resolve_or_create_location(db, location_name.strip())
        resolved_loc_id = int(loc["id"])

    existing = None
    if short_code:
        existing = db.fetch_one("SELECT * FROM box WHERE upper(short_code) = upper(%s)", (short_code.strip(),))
    if existing is None and box_number is not None:
        existing = db.fetch_one("SELECT * FROM box WHERE box_number = %s", (box_number,))

    now = datetime.now(UTC)
    if existing:
        new_num = box_number if box_number is not None else existing["box_number"]
        new_status = status if status is not None else existing["status"]
        if new_num is not None and new_status == "unassigned":
            new_status = "packing"
        updated = db.fetch_one(
            """
            UPDATE box
            SET
                box_number = %s,
                title = %s,
                category_room = %s,
                status = %s,
                is_fragile = %s,
                is_priority = %s,
                location_id = %s,
                position_hint = %s,
                notes = %s,
                updated_at = %s
            WHERE id = %s
            RETURNING *
            """,
            (
                new_num,
                title if title is not None else existing["title"],
                category_room if category_room is not None else existing["category_room"],
                new_status,
                is_fragile if is_fragile is not None else existing["is_fragile"],
                is_priority if is_priority is not None else existing["is_priority"],
                resolved_loc_id if resolved_loc_id is not None else existing["location_id"],
                position_hint if position_hint is not None else existing["position_hint"],
                notes if notes is not None else existing["notes"],
                now,
                existing["id"],
            ),
        )
        assert updated is not None
        return updated

    assigned_num = box_number if box_number is not None else next_box_number(db)
    assigned_code = short_code.strip().upper() if short_code else unique_short_code(db)
    created = db.fetch_one(
        """
        INSERT INTO box (
            box_number, short_code, title, category_room, status,
            is_fragile, is_priority, location_id, position_hint, notes,
            created_by_user_id, updated_at
        )
        VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
        RETURNING *
        """,
        (
            assigned_num,
            assigned_code,
            (title or "").strip(),
            (category_room or "").strip(),
            status or "packing",
            bool(is_fragile) if is_fragile is not None else False,
            bool(is_priority) if is_priority is not None else False,
            resolved_loc_id,
            (position_hint or "").strip(),
            (notes or "").strip(),
            user_id,
            now,
        ),
    )
    assert created is not None
    return created


def add_items_to_box(
    db: Database,
    box_id: int,
    items: list[dict[str, Any]],
    *,
    default_source: str = "manual",
) -> list[dict[str, Any]]:
    """Add items to a box; for AI source, avoid creating exact duplicate names already in the box."""
    existing_names = {
        str(r["name"]).strip().lower()
        for r in db.fetch_all("SELECT name FROM box_item WHERE box_id = %s", (box_id,))
    }
    created: list[dict[str, Any]] = []
    for raw in items:
        name = str(raw.get("name") or "").strip()
        if not name:
            continue
        source = str(raw.get("source") or default_source)
        if source not in ("manual", "ai"):
            source = default_source
        if source == "ai" and name.lower() in existing_names:
            continue
        qty = max(1, int(raw.get("quantity") or 1))
        row = db.fetch_one(
            """
            INSERT INTO box_item (box_id, name, quantity, color_details, category, notes, source, confidence)
            VALUES (%s, %s, %s, %s, %s, %s, %s, %s)
            RETURNING *
            """,
            (
                box_id,
                name,
                qty,
                str(raw.get("color_details") or "").strip(),
                str(raw.get("category") or "").strip(),
                str(raw.get("notes") or "").strip(),
                source,
                raw.get("confidence"),
            ),
        )
        if row:
            created.append(row)
            existing_names.add(name.lower())

    db.execute("UPDATE box SET updated_at = %s WHERE id = %s", (datetime.now(UTC), box_id))
    return created


def tag_boxes_in_location_photo(
    db: Database,
    media_id: int,
    tags: list[dict[str, Any]],
    *,
    update_box_location: bool = True,
) -> list[dict[str, Any]]:
    """Link visible giant box numbers in a storage-unit overview photo to their boxes."""
    media = db.fetch_one("SELECT * FROM media_asset WHERE id = %s", (media_id,))
    if not media:
        raise ValueError("Media asset not found")

    results: list[dict[str, Any]] = []
    for tag in tags:
        ref = tag.get("box_ref") or tag.get("box_number")
        if ref is None:
            continue
        box = resolve_box_row(db, ref)
        if box is None:
            num = parse_box_number_hint(str(ref))
            if num is None:
                continue
            box = upsert_box_record(
                db,
                box_number=num,
                status="in_storage",
                location_id=media["location_id"],
                position_hint=str(tag.get("position_hint") or "").strip(),
            )
        pos_hint = str(tag.get("position_hint") or "").strip()
        detected_label = str(tag.get("detected_label") or str(box["box_number"] or box["short_code"])).strip()
        row = db.fetch_one(
            """
            INSERT INTO location_photo_box_tag (media_id, box_id, position_hint, detected_label)
            VALUES (%s, %s, %s, %s)
            ON CONFLICT (media_id, box_id) DO UPDATE
            SET position_hint = EXCLUDED.position_hint,
                detected_label = EXCLUDED.detected_label
            RETURNING *
            """,
            (media_id, int(box["id"]), pos_hint, detected_label),
        )
        if update_box_location:
            db.execute(
                """
                UPDATE box
                SET
                    location_id = COALESCE(%s, location_id),
                    position_hint = CASE WHEN %s <> '' THEN %s ELSE position_hint END,
                    status = CASE WHEN status IN ('packing', 'sealed') THEN 'in_storage' ELSE status END,
                    updated_at = %s
                WHERE id = %s
                """,
                (media["location_id"], pos_hint, pos_hint, datetime.now(UTC), int(box["id"])),
            )
        results.append(
            {
                "tag_id": int(row["id"]) if row else None,
                "box_id": int(box["id"]),
                "box_number": box["box_number"],
                "position_hint": pos_hint,
                "detected_label": detected_label,
            }
        )
    return results


def store_local_media(
    db: Database,
    storage: MediaStorage,
    *,
    raw_bytes: bytes,
    filename: str,
    mime_type: str,
    media_kind: str,
    scope: str,
    box_id: int | None = None,
    location_id: int | None = None,
    disposition_id: int | None = None,
    caption: str = "",
    transcript: str = "",
    visual_notes: str = "",
    external_source: str | None = None,
    external_id: str | None = None,
    external_url: str | None = None,
    user_id: int | None = None,
) -> dict[str, Any]:
    if scope not in VALID_SCOPES:
        raise ValueError(f"Invalid scope: {scope}")
    if media_kind not in ("photo", "video"):
        raise ValueError(f"Invalid media_kind: {media_kind}")

    ext = Path(filename).suffix.lstrip(".").lower() or ("jpg" if media_kind == "photo" else "mp4")

    if media_kind == "photo":
        processed = process_photo_bytes(storage, raw_bytes, fallback_ext=ext)
        media_row = db.fetch_one(
            """
            INSERT INTO media_asset (
                media_kind, scope, box_id, location_id, disposition_id,
                storage_mode, rel_path, medium_path, thumb_path,
                mime_type, byte_size, width, height,
                external_source, external_id, external_url,
                caption, transcript, visual_notes, uploaded_by_user_id
            )
            VALUES (%s, %s, %s, %s, %s, 'local', %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
            RETURNING *
            """,
            (
                "photo",
                scope,
                box_id,
                location_id,
                disposition_id,
                processed.rel_path,
                processed.medium_path,
                processed.thumb_path,
                processed.mime_type,
                processed.byte_size,
                processed.width,
                processed.height,
                external_source,
                external_id,
                external_url,
                caption.strip(),
                transcript.strip(),
                visual_notes.strip(),
                user_id,
            ),
        )
        assert media_row is not None
        return format_media_row(media_row, [])

    # Video path: write temp file, run ffprobe + ffmpeg keyframe extraction
    with tempfile.NamedTemporaryFile(suffix=f".{ext}", delete=True) as tmp:
        tmp.write(raw_bytes)
        tmp.flush()
        return store_local_media_from_path(
            db,
            storage,
            src_path=Path(tmp.name),
            filename=filename,
            mime_type=mime_type,
            media_kind="video",
            scope=scope,
            box_id=box_id,
            location_id=location_id,
            disposition_id=disposition_id,
            caption=caption,
            transcript=transcript,
            visual_notes=visual_notes,
            external_source=external_source,
            external_id=external_id,
            external_url=external_url,
            user_id=user_id,
        )


def store_local_media_from_path(
    db: Database,
    storage: MediaStorage,
    *,
    src_path: Path,
    filename: str,
    mime_type: str,
    media_kind: str,
    scope: str,
    box_id: int | None = None,
    location_id: int | None = None,
    disposition_id: int | None = None,
    caption: str = "",
    transcript: str = "",
    visual_notes: str = "",
    external_source: str | None = None,
    external_id: str | None = None,
    external_url: str | None = None,
    user_id: int | None = None,
) -> dict[str, Any]:
    """Process and persist a photo or video directly from an on-disk file path (zero full-file RAM buffer for videos)."""
    if scope not in VALID_SCOPES:
        raise ValueError(f"Invalid scope: {scope}")
    if media_kind not in ("photo", "video"):
        raise ValueError(f"Invalid media_kind: {media_kind}")

    if media_kind == "photo":
        return store_local_media(
            db,
            storage,
            raw_bytes=src_path.read_bytes(),
            filename=filename,
            mime_type=mime_type,
            media_kind="photo",
            scope=scope,
            box_id=box_id,
            location_id=location_id,
            disposition_id=disposition_id,
            caption=caption,
            transcript=transcript,
            visual_notes=visual_notes,
            external_source=external_source,
            external_id=external_id,
            external_url=external_url,
            user_id=user_id,
        )

    ext = Path(filename).suffix.lstrip(".").lower() or "mp4"
    vproc = process_video_file(storage, src_path, mime_type=mime_type or "video/mp4", ext=ext)

    media_row = db.fetch_one(
        """
        INSERT INTO media_asset (
            media_kind, scope, box_id, location_id, disposition_id,
            storage_mode, rel_path, medium_path, thumb_path,
            mime_type, byte_size, duration_sec, width, height,
            external_source, external_id, external_url,
            caption, transcript, visual_notes, uploaded_by_user_id
        )
        VALUES (%s, %s, %s, %s, %s, 'local', %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
        RETURNING *
        """,
        (
            "video",
            scope,
            box_id,
            location_id,
            disposition_id,
            vproc.rel_path,
            vproc.medium_path,
            vproc.thumb_path,
            vproc.mime_type,
            vproc.byte_size,
            vproc.duration_sec,
            vproc.width,
            vproc.height,
            external_source,
            external_id,
            external_url,
            caption.strip(),
            transcript.strip(),
            visual_notes.strip(),
            user_id,
        ),
    )
    assert media_row is not None
    kf_rows: list[dict[str, Any]] = []
    for kf in vproc.keyframes:
        inserted = db.fetch_one(
            """
            INSERT INTO media_keyframe (media_id, frame_index, timestamp_sec, rel_path, thumb_path)
            VALUES (%s, %s, %s, %s, %s)
            RETURNING *
            """,
            (int(media_row["id"]), kf.frame_index, kf.timestamp_sec, kf.rel_path, kf.thumb_path),
        )
        if inserted:
            kf_rows.append(inserted)
    return format_media_row(media_row, kf_rows)


def attach_external_media(
    db: Database,
    *,
    media_kind: str,
    scope: str,
    external_source: str,
    external_id: str,
    external_url: str = "",
    box_id: int | None = None,
    location_id: int | None = None,
    disposition_id: int | None = None,
    caption: str = "",
    transcript: str = "",
    visual_notes: str = "",
    captured_at: datetime | None = None,
    user_id: int | None = None,
) -> dict[str, Any]:
    row = db.fetch_one(
        """
        INSERT INTO media_asset (
            media_kind, scope, box_id, location_id, disposition_id,
            storage_mode, external_source, external_id, external_url,
            caption, transcript, visual_notes, captured_at, uploaded_by_user_id
        )
        VALUES (%s, %s, %s, %s, %s, 'external_ref', %s, %s, %s, %s, %s, %s, %s, %s)
        ON CONFLICT (external_source, external_id) DO UPDATE
        SET
            scope = EXCLUDED.scope,
            box_id = COALESCE(EXCLUDED.box_id, media_asset.box_id),
            location_id = COALESCE(EXCLUDED.location_id, media_asset.location_id),
            disposition_id = COALESCE(EXCLUDED.disposition_id, media_asset.disposition_id),
            external_url = CASE WHEN EXCLUDED.external_url <> '' THEN EXCLUDED.external_url ELSE media_asset.external_url END,
            caption = CASE WHEN EXCLUDED.caption <> '' THEN EXCLUDED.caption ELSE media_asset.caption END,
            transcript = CASE WHEN EXCLUDED.transcript <> '' THEN EXCLUDED.transcript ELSE media_asset.transcript END,
            visual_notes = CASE WHEN EXCLUDED.visual_notes <> '' THEN EXCLUDED.visual_notes ELSE media_asset.visual_notes END
        RETURNING *
        """,
        (
            media_kind,
            scope,
            box_id,
            location_id,
            disposition_id,
            external_source.strip(),
            external_id.strip(),
            external_url.strip(),
            caption.strip(),
            transcript.strip(),
            visual_notes.strip(),
            captured_at,
            user_id,
        ),
    )
    assert row is not None
    return format_media_row(row, [])


def create_upload_ticket_record(
    db: Database,
    settings: Settings,
    *,
    target_scope: str,
    media_kind: str,
    box_id: int | None = None,
    location_id: int | None = None,
    disposition_id: int | None = None,
    expected_filename: str = "",
    caption: str = "",
    transcript: str = "",
    visual_notes: str = "",
    external_source: str | None = None,
    external_id: str | None = None,
    external_url: str | None = None,
    user_id: int | None = None,
) -> dict[str, Any]:
    if target_scope not in VALID_SCOPES:
        raise ValueError(f"Invalid target_scope: {target_scope}")
    if media_kind not in ("photo", "video"):
        raise ValueError(f"Invalid media_kind: {media_kind}")

    raw_token = mint_token(UPLOAD_TICKET_PREFIX, 32)
    token_hash = keyed_hash(settings.session_key, raw_token, context=UPLOAD_TICKET_CTX)
    expires_at = datetime.now(UTC) + UPLOAD_TICKET_TTL
    row = db.fetch_one(
        """
        INSERT INTO upload_ticket (
            token_hash, created_by_user_id, target_scope,
            box_id, location_id, disposition_id,
            media_kind, expected_filename, caption, transcript, visual_notes,
            external_source, external_id, external_url, max_bytes, expires_at
        )
        VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
        RETURNING id, expires_at
        """,
        (
            token_hash,
            user_id,
            target_scope,
            box_id,
            location_id,
            disposition_id,
            media_kind,
            expected_filename.strip(),
            caption.strip(),
            transcript.strip(),
            visual_notes.strip(),
            external_source.strip() if external_source else None,
            external_id.strip() if external_id else None,
            external_url.strip() if external_url else None,
            settings.max_upload_bytes,
            expires_at,
        ),
    )
    assert row is not None
    return {
        "ticket_id": int(row["id"]),
        "upload_url": f"{settings.public_origin}/api/uploads/t/{raw_token}",
        "upload_path": f"/api/uploads/t/{raw_token}",
        "method": "PUT",
        "accepts_multipart_post": True,
        "media_kind": media_kind,
        "target_scope": target_scope,
        "max_bytes": settings.max_upload_bytes,
        "expires_at": row["expires_at"].isoformat(),
    }


def unified_search(
    db: Database,
    query: str,
    *,
    scope: str = "all",
    location_id: int | None = None,
    status_filter: str | None = None,
    limit: int = 25,
) -> dict[str, Any]:
    """Weighted FTS + pg_trgm fuzzy + substring search across boxes, items, media, and dispositions."""
    q = query.strip()
    compact_q = re.sub(r"\s+", "", q)
    like_pat = f"%{q}%"
    compact_like = f"%{compact_q}%"
    box_num_hint = parse_box_number_hint(q)
    loc_paths = location_path_map(db)

    boxes_out: list[dict[str, Any]] = []
    if scope in ("all", "boxes"):
        rows = db.fetch_all(
            """
            WITH box_hits AS (
                SELECT
                    b.id,
                    GREATEST(
                        CASE WHEN %s::int IS NOT NULL AND b.box_number = %s::int THEN 5.0 ELSE 0.0 END,
                        CASE WHEN upper(b.short_code) = upper(%s) THEN 5.0 ELSE 0.0 END,
                        ts_rank(
                            to_tsvector('english', coalesce(b.title,'') || ' ' || coalesce(b.category_room,'') || ' ' || coalesce(b.position_hint,'') || ' ' || coalesce(b.notes,'')),
                            plainto_tsquery('english', %s)
                        ) * 2.0,
                        similarity(coalesce(b.title,'') || ' ' || coalesce(b.notes,''), %s),
                        CASE WHEN b.title ILIKE %s OR b.notes ILIKE %s OR b.category_room ILIKE %s OR b.position_hint ILIKE %s THEN 0.8 ELSE 0.0 END
                    ) AS direct_score
                FROM box b
                WHERE (%s::bigint IS NULL OR b.location_id = %s::bigint)
                  AND (%s::text IS NULL OR b.status = %s::text)
            ),
            item_hits AS (
                SELECT
                    i.box_id,
                    MAX(GREATEST(
                        ts_rank(
                            to_tsvector('english', coalesce(i.name,'') || ' ' || coalesce(i.color_details,'') || ' ' || coalesce(i.category,'') || ' ' || coalesce(i.notes,'')),
                            plainto_tsquery('english', %s)
                        ) * 2.5,
                        similarity(i.name, %s) * 1.6,
                        similarity(replace(lower(i.name), ' ', ''), lower(%s)) * 1.8,
                        CASE WHEN i.name ILIKE %s OR i.color_details ILIKE %s OR i.notes ILIKE %s
                             OR replace(lower(i.name), ' ', '') ILIKE lower(%s) THEN 1.2 ELSE 0.0 END
                    )) AS item_score,
                    array_agg(i.name) FILTER (
                        WHERE i.name ILIKE %s OR i.color_details ILIKE %s OR i.notes ILIKE %s
                           OR replace(lower(i.name), ' ', '') ILIKE lower(%s)
                           OR similarity(i.name, %s) > 0.28
                           OR to_tsvector('english', coalesce(i.name,'') || ' ' || coalesce(i.color_details,'') || ' ' || coalesce(i.notes,'')) @@ plainto_tsquery('english', %s)
                    ) AS matched_items
                FROM box_item i
                GROUP BY i.box_id
            ),
            media_hits AS (
                SELECT
                    m.box_id,
                    MAX(GREATEST(
                        ts_rank(
                            to_tsvector('english', coalesce(m.caption,'') || ' ' || coalesce(m.transcript,'') || ' ' || coalesce(m.visual_notes,'')),
                            plainto_tsquery('english', %s)
                        ) * 2.0,
                        similarity(coalesce(m.visual_notes,'') || ' ' || coalesce(m.transcript,''), %s) * 1.4,
                        CASE WHEN m.caption ILIKE %s OR m.transcript ILIKE %s OR m.visual_notes ILIKE %s
                             OR replace(lower(coalesce(m.visual_notes,'') || ' ' || coalesce(m.transcript,'')), ' ', '') ILIKE lower(%s)
                             THEN 1.0 ELSE 0.0 END
                    )) AS media_score
                FROM media_asset m
                WHERE m.box_id IS NOT NULL
                GROUP BY m.box_id
            )
            SELECT
                b.*,
                GREATEST(bh.direct_score, COALESCE(ih.item_score, 0), COALESCE(mh.media_score, 0)) AS score,
                COALESCE(ih.matched_items, ARRAY[]::text[]) AS matched_items,
                (SELECT id FROM media_asset m2 WHERE m2.box_id = b.id AND m2.thumb_path IS NOT NULL ORDER BY m2.created_at DESC LIMIT 1) AS cover_media_id
            FROM box b
            JOIN box_hits bh ON bh.id = b.id
            LEFT JOIN item_hits ih ON ih.box_id = b.id
            LEFT JOIN media_hits mh ON mh.box_id = b.id
            WHERE GREATEST(bh.direct_score, COALESCE(ih.item_score, 0), COALESCE(mh.media_score, 0)) > 0.25
            ORDER BY score DESC, b.box_number ASC NULLS LAST
            LIMIT %s
            """,
            (
                box_num_hint,
                box_num_hint,
                q,
                q,
                q,
                like_pat,
                like_pat,
                like_pat,
                like_pat,
                location_id,
                location_id,
                status_filter,
                status_filter,
                q,
                q,
                compact_q,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                q,
                q,
                q,
                q,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                limit,
            ),
        )
        for r in rows:
            lid = int(r["location_id"]) if r["location_id"] is not None else None
            boxes_out.append(
                {
                    "id": int(r["id"]),
                    "box_number": r["box_number"],
                    "short_code": r["short_code"],
                    "title": r["title"],
                    "category_room": r["category_room"],
                    "status": r["status"],
                    "location_id": lid,
                    "location_path": loc_paths.get(lid, "") if lid is not None else "",
                    "position_hint": r["position_hint"],
                    "score": round(float(r["score"]), 3),
                    "matched_items": list(r["matched_items"] or [])[:6],
                    "thumb_url": f"/api/media/{int(r['cover_media_id'])}/thumb" if r["cover_media_id"] else None,
                }
            )

    dispositions_out: list[dict[str, Any]] = []
    if scope in ("all", "dispositions"):
        d_rows = db.fetch_all(
            """
            SELECT
                d.*,
                GREATEST(
                    ts_rank(
                        to_tsvector('english', coalesce(d.name,'') || ' ' || coalesce(d.color_details,'') || ' ' || coalesce(d.recipient_or_buyer,'') || ' ' || coalesce(d.notes,'')),
                        plainto_tsquery('english', %s)
                    ) * 2.0,
                    similarity(d.name, %s) * 1.6,
                    similarity(replace(lower(d.name), ' ', ''), lower(%s)) * 1.8,
                    CASE WHEN d.name ILIKE %s OR d.color_details ILIKE %s OR d.notes ILIKE %s OR d.disposition ILIKE %s
                         OR replace(lower(d.name), ' ', '') ILIKE lower(%s) THEN 1.0 ELSE 0.0 END
                ) AS score
            FROM disposition_item d
            WHERE GREATEST(
                ts_rank(
                    to_tsvector('english', coalesce(d.name,'') || ' ' || coalesce(d.color_details,'') || ' ' || coalesce(d.recipient_or_buyer,'') || ' ' || coalesce(d.notes,'')),
                    plainto_tsquery('english', %s)
                ) * 2.0,
                similarity(d.name, %s) * 1.6,
                similarity(replace(lower(d.name), ' ', ''), lower(%s)) * 1.8,
                CASE WHEN d.name ILIKE %s OR d.color_details ILIKE %s OR d.notes ILIKE %s OR d.disposition ILIKE %s
                     OR replace(lower(d.name), ' ', '') ILIKE lower(%s) THEN 1.0 ELSE 0.0 END
            ) > 0.25
            ORDER BY score DESC, d.occurred_at DESC
            LIMIT %s
            """,
            (
                q,
                q,
                compact_q,
                like_pat,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                q,
                q,
                compact_q,
                like_pat,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                limit,
            ),
        )
        for r in d_rows:
            lid = int(r["location_id"]) if r["location_id"] is not None else None
            dispositions_out.append(
                {
                    "id": int(r["id"]),
                    "name": r["name"],
                    "disposition": r["disposition"],
                    "color_details": r["color_details"],
                    "recipient_or_buyer": r["recipient_or_buyer"],
                    "location_path": loc_paths.get(lid, "") if lid is not None else "",
                    "notes": r["notes"],
                    "occurred_at": r["occurred_at"].isoformat(),
                    "score": round(float(r["score"]), 3),
                }
            )

    media_out: list[dict[str, Any]] = []
    if scope in ("all", "media"):
        m_rows = db.fetch_all(
            """
            SELECT
                m.*,
                b.box_number,
                GREATEST(
                    ts_rank(
                        to_tsvector('english', coalesce(m.caption,'') || ' ' || coalesce(m.transcript,'') || ' ' || coalesce(m.visual_notes,'')),
                        plainto_tsquery('english', %s)
                    ) * 2.0,
                    similarity(coalesce(m.visual_notes,'') || ' ' || coalesce(m.transcript,''), %s) * 1.5,
                    CASE WHEN m.caption ILIKE %s OR m.transcript ILIKE %s OR m.visual_notes ILIKE %s
                         OR replace(lower(coalesce(m.visual_notes,'') || ' ' || coalesce(m.transcript,'')), ' ', '') ILIKE lower(%s)
                         THEN 1.0 ELSE 0.0 END
                ) AS score
            FROM media_asset m
            LEFT JOIN box b ON b.id = m.box_id
            WHERE GREATEST(
                ts_rank(
                    to_tsvector('english', coalesce(m.caption,'') || ' ' || coalesce(m.transcript,'') || ' ' || coalesce(m.visual_notes,'')),
                    plainto_tsquery('english', %s)
                ) * 2.0,
                similarity(coalesce(m.visual_notes,'') || ' ' || coalesce(m.transcript,''), %s) * 1.5,
                CASE WHEN m.caption ILIKE %s OR m.transcript ILIKE %s OR m.visual_notes ILIKE %s
                     OR replace(lower(coalesce(m.visual_notes,'') || ' ' || coalesce(m.transcript,'')), ' ', '') ILIKE lower(%s)
                     THEN 1.0 ELSE 0.0 END
            ) > 0.25
            ORDER BY score DESC, m.created_at DESC
            LIMIT %s
            """,
            (
                q,
                q,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                q,
                q,
                like_pat,
                like_pat,
                like_pat,
                compact_like,
                limit,
            ),
        )
        for r in m_rows:
            formatted = format_media_row(r)
            formatted["box_number"] = r["box_number"]
            formatted["score"] = round(float(r["score"]), 3)
            media_out.append(formatted)

    return {
        "query": q,
        "boxes": boxes_out,
        "dispositions": dispositions_out,
        "media": media_out,
    }
