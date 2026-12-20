"""Server-side Gemini API multimodal video & photo auto-analyzer.

Watches uploaded walkthrough videos (both visual frames AND spoken audio narration)
and inspects photos using the Gemini Developer REST API, then automatically updates
box numbers, items, transcripts, visual notes, storage-wall box tags, and
donated/sold records in PostgreSQL.
"""

from __future__ import annotations

import base64
import json
import logging
import re
import shutil
import subprocess
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import httpx

from moving.api import service
from moving.config import Settings
from moving.db import Database
from moving.media.storage import MediaStorage

log = logging.getLogger("moving.analyzer")

GEMINI_BASE_URL = "https://generativelanguage.googleapis.com"
INLINE_MAX_BYTES = 14 * 1024 * 1024
VIDEO_PROXY_THRESHOLD_BYTES = 6 * 1024 * 1024
FILES_POLL_TIMEOUT_SEC = 180.0
FILES_POLL_INTERVAL_SEC = 2.0

_PLACEHOLDER_DISPOSITION_LABELS = frozenset(
    {
        "donated items",
        "sold items",
        "trashed / recycled",
        "loose in storage",
        "kept with us",
        "donated item (photo)",
        "sold item (photo)",
        "trashed item (photo)",
        "loose item (photo)",
        "item with us (photo)",
    }
)


class AnalysisError(RuntimeError):
    """Raised when server-side Gemini analysis cannot complete."""


def _transcode_video_proxy(src_path: Path, dst_path: Path) -> bool:
    """Create a compact 720p/2fps MP4 with clear mono audio for fast Gemini upload."""
    ffmpeg_bin = shutil.which("ffmpeg")
    if not ffmpeg_bin:
        return False
    try:
        proc = subprocess.run(  # noqa: S603
            [
                ffmpeg_bin,
                "-y",
                "-i",
                str(src_path),
                "-vf",
                "scale='min(720,iw)':-2,fps=2",
                "-c:v",
                "libx264",
                "-preset",
                "veryfast",
                "-crf",
                "28",
                "-c:a",
                "aac",
                "-ac",
                "1",
                "-b:a",
                "64k",
                "-movflags",
                "+faststart",
                str(dst_path),
            ],
            capture_output=True,
            timeout=120,
            check=False,
        )
        return proc.returncode == 0 and dst_path.is_file() and dst_path.stat().st_size > 0
    except Exception as exc:  # noqa: BLE001
        log.warning("ffmpeg AI proxy transcode failed: %s", exc)
        return False


def _prepare_media_payload(
    storage: MediaStorage,
    media_row: dict[str, Any],
) -> tuple[Path, str, Path | None]:
    """Return (file_path, mime_type, temp_path_to_cleanup)."""
    kind = str(media_row.get("media_kind") or "photo")
    if kind == "photo":
        rel = media_row.get("medium_path") or media_row.get("rel_path")
        if not rel:
            raise AnalysisError("No local image file is stored for this media item.")
        full = storage.resolve_rel(rel)
        if not full.is_file():
            raise AnalysisError("Image file is missing on disk.")
        mime = "image/jpeg" if rel == media_row.get("medium_path") else (media_row.get("mime_type") or "image/jpeg")
        return full, mime, None

    rel = media_row.get("rel_path")
    if not rel:
        raise AnalysisError("No local video file is stored for this media item.")
    full = storage.resolve_rel(rel)
    if not full.is_file():
        raise AnalysisError("Video file is missing on disk.")

    size = full.stat().st_size
    suffix = full.suffix.lower()
    if size > VIDEO_PROXY_THRESHOLD_BYTES or suffix != ".mp4":
        tmp_dir = Path(tempfile.mkdtemp(prefix="moving_ai_"))
        proxy = tmp_dir / "proxy.mp4"
        if _transcode_video_proxy(full, proxy):
            return proxy, "video/mp4", tmp_dir
        shutil.rmtree(tmp_dir, ignore_errors=True)

    mime = media_row.get("mime_type") or "video/mp4"
    if not mime.startswith("video/"):
        mime = "video/mp4"
    return full, mime, None


def _build_prompt(
    *,
    media_kind: str,
    current_scope: str,
    existing_box_number: int | None,
    existing_locations: list[str],
    existing_caption: str,
) -> str:
    loc_hint = ", ".join(existing_locations[:25]) if existing_locations else "(none saved yet)"
    box_hint = f"Box #{existing_box_number}" if existing_box_number is not None else "unknown (read or listen for it)"
    cap_hint = existing_caption.strip() or "(none)"

    return f"""You are the AI inventory cataloger for a family's Moving Management app.
Carefully {"watch the ENTIRE video AND listen closely to ALL spoken narration" if media_kind == "video" else "inspect this photo"}.

Context:
- Current media scope: {current_scope}
- Currently linked box: {box_hint}
- User note/caption: {cap_hint}
- Known storage locations: {loc_hint}

Instructions:
1. Determine what this media shows:
   - "box": Inside or outside of a moving box (single box photo or narrated box walkthrough video).
   - "location": Storage unit / garage wall overview photo showing multiple stacked boxes with visible giant numbers.
   - "disposition": Pile or item being donated, sold, trashed, or kept loose.
2. For a "box":
   - Read any giant handwritten or printed box number OR listen for the speaker saying a box number (e.g. "This is box 14"). Put the integer in `box_number` (or null if none).
   - Extract EVERY item mentioned aloud OR visible in the box into `items` (include color, material, quantity, and rough category).
   - Provide a concise `box_title` (e.g. "Kitchen Linens & Tableware") and `category_room` (e.g. "Kitchen", "Garage", "Master Bedroom", "Living Room", "Office", "Kids", "Holiday").
   - Set `is_fragile` / `is_priority` if glass/delicate or "open first" is shown/mentioned.
   - If a storage location or stack position is mentioned or visible, fill `location_name` (match one of the known storage locations if applicable) and `position_hint`.
3. For a "location" overview photo:
   - List EVERY visible box number in `wall_box_tags` with its approximate `position_hint` (e.g. "bottom-left, under Box 19", "top row center") and `detected_label`.
4. For a "disposition" (donated/sold/trashed/loose):
   - Fill `disposition` with `kind`, descriptive `name`, `color_details`, `recipient_or_buyer` (if mentioned), and `notes`.
5. ALWAYS fill:
   - `caption`: Short 1-line human summary (max 120 chars).
   - `transcript`: Verbatim spoken transcript from the video audio (empty string "" if silent or photo).
   - `visual_notes`: Rich, thorough visual description of EVERY object, color, pattern, fabric, brand, and background item visible — INCLUDING items not named aloud — so future searches like "green tablecloth" succeed.

Return ONLY valid JSON with this exact structure (no markdown):
{{
  "detected_scope": "box" | "location" | "disposition",
  "box_number": integer or null,
  "box_title": string,
  "category_room": string,
  "is_fragile": boolean,
  "is_priority": boolean,
  "location_name": string,
  "position_hint": string,
  "caption": string,
  "transcript": string,
  "visual_notes": string,
  "items": [
    {{
      "name": string,
      "quantity": integer,
      "color_details": string,
      "category": string,
      "notes": string
    }}
  ],
  "wall_box_tags": [
    {{
      "box_number": integer,
      "position_hint": string,
      "detected_label": string
    }}
  ],
  "disposition": {{
    "kind": "donated" | "sold" | "trashed" | "loose" | "with_us",
    "name": string,
    "color_details": string,
    "recipient_or_buyer": string,
    "notes": string
  }} or null
}}"""


def _upload_gemini_file(
    client: httpx.Client,
    *,
    api_key: str,
    file_path: Path,
    mime_type: str,
    display_name: str,
) -> tuple[str, str]:
    """Upload media via Gemini Resumable Files API and wait until ACTIVE. Returns (file_name, file_uri)."""
    num_bytes = file_path.stat().st_size
    start_resp = client.post(
        f"{GEMINI_BASE_URL}/upload/v1beta/files",
        headers={
            "x-goog-api-key": api_key,
            "X-Goog-Upload-Protocol": "resumable",
            "X-Goog-Upload-Command": "start",
            "X-Goog-Upload-Header-Content-Length": str(num_bytes),
            "X-Goog-Upload-Header-Content-Type": mime_type,
            "Content-Type": "application/json",
        },
        json={"file": {"display_name": display_name}},
        timeout=30.0,
    )
    if start_resp.status_code >= 400:
        raise AnalysisError(f"Gemini file upload start failed ({start_resp.status_code}): {start_resp.text[:200]}")

    upload_url = start_resp.headers.get("x-goog-upload-url")
    if not upload_url:
        raise AnalysisError("Gemini file upload did not return an upload URL.")

    raw = file_path.read_bytes()
    put_resp = client.put(
        upload_url,
        headers={
            "Content-Length": str(num_bytes),
            "X-Goog-Upload-Offset": "0",
            "X-Goog-Upload-Command": "upload, finalize",
        },
        content=raw,
        timeout=180.0,
    )
    if put_resp.status_code >= 400:
        raise AnalysisError(f"Gemini file bytes upload failed ({put_resp.status_code}): {put_resp.text[:200]}")

    file_obj = (put_resp.json() or {}).get("file") or {}
    file_name = str(file_obj.get("name") or "")
    file_uri = str(file_obj.get("uri") or "")
    state = str(file_obj.get("state") or "ACTIVE")
    if not file_name or not file_uri:
        raise AnalysisError("Gemini file upload returned incomplete metadata.")

    deadline = time.monotonic() + FILES_POLL_TIMEOUT_SEC
    while state == "PROCESSING":
        if time.monotonic() > deadline:
            raise AnalysisError("Timed out waiting for Gemini to process uploaded video.")
        time.sleep(FILES_POLL_INTERVAL_SEC)
        poll_resp = client.get(
            f"{GEMINI_BASE_URL}/v1beta/{file_name}",
            headers={"x-goog-api-key": api_key},
            timeout=20.0,
        )
        if poll_resp.status_code >= 400:
            raise AnalysisError(f"Gemini file status check failed ({poll_resp.status_code}).")
        poll_obj = poll_resp.json() or {}
        state = str(poll_obj.get("state") or "")
        file_uri = str(poll_obj.get("uri") or file_uri)

    if state and state != "ACTIVE":
        raise AnalysisError(f"Gemini file processing failed with state={state}.")

    return file_name, file_uri


def _delete_gemini_file(client: httpx.Client, *, api_key: str, file_name: str) -> None:
    try:
        client.delete(
            f"{GEMINI_BASE_URL}/v1beta/{file_name}",
            headers={"x-goog-api-key": api_key},
            timeout=15.0,
        )
    except Exception as exc:  # noqa: BLE001
        log.debug("Failed to delete temporary Gemini file %s: %s", file_name, exc)


def _extract_json_object(raw_text: str) -> dict[str, Any]:
    text = raw_text.strip()
    if text.startswith("```"):
        text = re.sub(r"^```(?:json)?\s*", "", text)
        text = re.sub(r"\s*```$", "", text)
    try:
        parsed = json.loads(text)
    except json.JSONDecodeError:
        m = re.search(r"\{.*\}", text, flags=re.S)
        if not m:
            raise AnalysisError("Gemini returned non-JSON analysis output.") from None
        parsed = json.loads(m.group(0))
    if not isinstance(parsed, dict):
        raise AnalysisError("Gemini analysis output was not a JSON object.")
    return parsed


def _format_gemini_error(status_code: int, raw_body: str, action: str) -> str:
    try:
        parsed = json.loads(raw_body)
        if isinstance(parsed, dict):
            err = parsed.get("error")
            msg = str(err.get("message") if isinstance(err, dict) else "").strip()
            if msg:
                return f"{action} ({status_code}): {msg[:260]}"
    except ValueError:
        log.debug("Non-JSON Gemini error response (%s)", status_code)
    return f"{action} ({status_code}): {raw_body.strip()[:220]}"


def call_gemini_for_media(
    *,
    settings: Settings,
    file_path: Path,
    mime_type: str,
    prompt: str,
    http_client: httpx.Client | None = None,
    on_stage: Any | None = None,
) -> dict[str, Any]:
    """Send photo or video to Gemini generateContent and parse the structured JSON reply."""
    if not settings.gemini_api_key:
        raise AnalysisError("GEMINI_API_KEY is not configured on the server.")

    owns_client = http_client is None
    client = http_client or httpx.Client(timeout=180.0)
    uploaded_file_name: str | None = None
    try:
        size = file_path.stat().st_size
        if size <= INLINE_MAX_BYTES:
            if on_stage:
                on_stage("Sending media to Gemini AI...")
            media_part: dict[str, Any] = {
                "inlineData": {
                    "mimeType": mime_type,
                    "data": base64.b64encode(file_path.read_bytes()).decode("ascii"),
                }
            }
        else:
            if on_stage:
                on_stage("Uploading video to Gemini Files API...")
            uploaded_file_name, file_uri = _upload_gemini_file(
                client,
                api_key=settings.gemini_api_key,
                file_path=file_path,
                mime_type=mime_type,
                display_name=file_path.name,
            )
            media_part = {
                "fileData": {
                    "mimeType": mime_type,
                    "fileUri": file_uri,
                }
            }

        if on_stage:
            is_vid = mime_type.startswith("video/")
            on_stage(
                "Gemini is watching video & listening to narration..."
                if is_vid
                else "Gemini is inspecting photo & reading labels..."
            )

        # Place text prompt AFTER media part per Gemini multimodal best practices
        body = {
            "contents": [
                {
                    "role": "user",
                    "parts": [media_part, {"text": prompt}],
                }
            ],
            "generationConfig": {
                "responseMimeType": "application/json",
                "temperature": 0.1,
            },
        }
        resp = client.post(
            f"{GEMINI_BASE_URL}/v1beta/models/{settings.gemini_model}:generateContent",
            headers={
                "x-goog-api-key": settings.gemini_api_key,
                "Content-Type": "application/json",
            },
            json=body,
            timeout=180.0,
        )
        if resp.status_code >= 400:
            raise AnalysisError(_format_gemini_error(resp.status_code, resp.text, "Gemini AI error"))

        payload = resp.json() or {}
        candidates = payload.get("candidates") or []
        if not candidates:
            raise AnalysisError("Gemini returned no candidates for this media.")
        parts = ((candidates[0].get("content") or {}).get("parts")) or []
        text_chunks = [
            str(p.get("text") or "")
            for p in parts
            if isinstance(p, dict) and p.get("text") and not p.get("thought")
        ]
        if not text_chunks:
            raise AnalysisError("Gemini returned an empty response.")
        return _extract_json_object("\n".join(text_chunks))
    finally:
        if uploaded_file_name:
            _delete_gemini_file(client, api_key=settings.gemini_api_key, file_name=uploaded_file_name)
        if owns_client:
            client.close()


def _parse_int(val: Any) -> int | None:
    if isinstance(val, bool) or val is None:
        return None
    if isinstance(val, int):
        return val if val > 0 else None
    if isinstance(val, str):
        return service.parse_box_number_hint(val)
    return None


def apply_analysis_to_media(
    db: Database,
    media_id: int,
    result: dict[str, Any],
    *,
    user_id: int | None = None,
) -> dict[str, Any]:
    """Persist Gemini analysis results into media_asset, box/box_item, wall tags, or disposition."""
    media = db.fetch_one("SELECT * FROM media_asset WHERE id = %s", (media_id,))
    if not media:
        raise AnalysisError(f"Media {media_id} not found.")

    caption = str(result.get("caption") or "").strip()[:500]
    transcript = str(result.get("transcript") or "").strip()[:20000]
    visual_notes = str(result.get("visual_notes") or "").strip()[:20000]

    # Preserve existing manual caption unless it's empty or a generic snap placeholder
    existing_caption = str(media.get("caption") or "").strip()
    new_caption = (
        caption
        if (caption and (not existing_caption or existing_caption.lower() in _PLACEHOLDER_DISPOSITION_LABELS))
        else existing_caption
    )
    new_transcript = transcript or str(media.get("transcript") or "").strip()
    new_visual_notes = visual_notes or str(media.get("visual_notes") or "").strip()

    scope = str(media["scope"])
    box_id: int | None = int(media["box_id"]) if media["box_id"] is not None else None
    location_id: int | None = int(media["location_id"]) if media["location_id"] is not None else None
    disposition_id: int | None = int(media["disposition_id"]) if media["disposition_id"] is not None else None

    detected_scope = str(result.get("detected_scope") or "").strip().lower()
    detected_box_num = _parse_int(result.get("box_number"))
    wall_tags = result.get("wall_box_tags") if isinstance(result.get("wall_box_tags"), list) else []
    raw_items = result.get("items") if isinstance(result.get("items"), list) else []
    disp_obj = result.get("disposition") if isinstance(result.get("disposition"), dict) else None

    summary_parts: list[str] = []

    # 1. Disposition photo/video (existing disposition snap or detected disposition from inbox)
    if disposition_id is not None or (scope == "inbox" and detected_scope == "disposition" and disp_obj):
        d_kind = str((disp_obj or {}).get("kind") or "donated").strip().lower()
        if d_kind not in service.VALID_DISPOSITIONS:
            d_kind = "donated"
        d_name = str((disp_obj or {}).get("name") or "").strip()[:200]
        d_color = str((disp_obj or {}).get("color_details") or "").strip()[:200]
        d_recip = str((disp_obj or {}).get("recipient_or_buyer") or "").strip()[:200]
        d_notes = str((disp_obj or {}).get("notes") or "").strip()[:2000]

        if disposition_id is not None:
            existing_disp = db.fetch_one("SELECT * FROM disposition_item WHERE id = %s", (disposition_id,))
            if existing_disp:
                cur_name = str(existing_disp["name"] or "").strip()
                final_name = (
                    d_name
                    if (d_name and (not cur_name or cur_name.lower() in _PLACEHOLDER_DISPOSITION_LABELS))
                    else cur_name
                )
                db.execute(
                    """
                    UPDATE disposition_item
                    SET name = %s,
                        color_details = CASE WHEN color_details = '' THEN %s ELSE color_details END,
                        recipient_or_buyer = CASE WHEN recipient_or_buyer = '' THEN %s ELSE recipient_or_buyer END,
                        notes = CASE WHEN notes = '' THEN %s ELSE notes END
                    WHERE id = %s
                    """,
                    (final_name, d_color, d_recip, d_notes or new_caption, disposition_id),
                )
                summary_parts.append(f"Identified {existing_disp['disposition']} item: {final_name}")
        else:
            final_name = d_name or new_caption or f"{d_kind.title()} item"
            created = db.fetch_one(
                """
                INSERT INTO disposition_item (name, disposition, color_details, recipient_or_buyer, notes, source, created_by_user_id)
                VALUES (%s, %s, %s, %s, %s, 'ai', %s)
                RETURNING id
                """,
                (final_name, d_kind, d_color, d_recip, d_notes or new_caption, user_id),
            )
            assert created is not None
            disposition_id = int(created["id"])
            scope = "disposition"
            summary_parts.append(f"Logged {d_kind} item: {final_name}")

    # 2. Storage-unit wall photo (existing location photo or detected location photo with box tags)
    elif location_id is not None or (scope == "inbox" and detected_scope == "location" and wall_tags):
        if location_id is None:
            loc_name = str(result.get("location_name") or "").strip()
            if loc_name:
                loc = service.resolve_or_create_location(db, loc_name)
                location_id = int(loc["id"])
        if location_id is not None:
            scope = "location"
        # Save media metadata first so tag_boxes_in_location_photo sees the location_id
        db.execute(
            """
            UPDATE media_asset
            SET scope = %s, location_id = %s, caption = %s, transcript = %s, visual_notes = %s
            WHERE id = %s
            """,
            (scope, location_id, new_caption, new_transcript, new_visual_notes, media_id),
        )
        clean_tags = [
            {
                "box_number": _parse_int(t.get("box_number")),
                "position_hint": str(t.get("position_hint") or "").strip(),
                "detected_label": str(t.get("detected_label") or "").strip(),
            }
            for t in wall_tags
            if isinstance(t, dict) and _parse_int(t.get("box_number")) is not None
        ]
        if clean_tags:
            tagged = service.tag_boxes_in_location_photo(db, media_id=media_id, tags=clean_tags, update_box_location=True)
            nums = ", ".join(f"#{t['box_number']}" for t in tagged if t.get("box_number"))
            summary_parts.append(f"Tagged {len(tagged)} box(es) in wall photo ({nums})")
        else:
            summary_parts.append("Visually indexed storage overview photo")

    # 3. Box photo or walkthrough video (already attached to a box, OR box_number detected!)
    elif box_id is not None or detected_box_num is not None:
        existing_box = db.fetch_one("SELECT * FROM box WHERE id = %s", (box_id,)) if box_id is not None else None
        if existing_box is None and detected_box_num is not None:
            existing_box = db.fetch_one("SELECT * FROM box WHERE box_number = %s", (detected_box_num,))

        ai_title = str(result.get("box_title") or "").strip()[:200]
        ai_room = str(result.get("category_room") or "").strip()[:100]
        ai_loc_name = str(result.get("location_name") or "").strip()[:150]
        ai_pos = str(result.get("position_hint") or "").strip()[:200]
        ai_fragile = bool(result.get("is_fragile")) if result.get("is_fragile") is not None else None
        ai_priority = bool(result.get("is_priority")) if result.get("is_priority") is not None else None

        if existing_box is not None:
            # Fill only blank fields so manual user edits are never overwritten
            box_id = int(existing_box["id"])
            resolved_loc_id = existing_box["location_id"]
            if resolved_loc_id is None and ai_loc_name:
                loc = service.resolve_or_create_location(db, ai_loc_name)
                resolved_loc_id = int(loc["id"])
            db.execute(
                """
                UPDATE box
                SET title = CASE WHEN title = '' THEN %s ELSE title END,
                    category_room = CASE WHEN category_room = '' THEN %s ELSE category_room END,
                    location_id = COALESCE(location_id, %s),
                    position_hint = CASE WHEN position_hint = '' THEN %s ELSE position_hint END,
                    is_fragile = is_fragile OR %s,
                    is_priority = is_priority OR %s,
                    status = CASE WHEN status = 'unassigned' THEN 'packing' ELSE status END
                WHERE id = %s
                """,
                (
                    ai_title,
                    ai_room,
                    resolved_loc_id,
                    ai_pos,
                    bool(ai_fragile),
                    bool(ai_priority),
                    box_id,
                ),
            )
            box_num_label = existing_box["box_number"] or existing_box["short_code"]
        else:
            created_box = service.upsert_box_record(
                db,
                box_number=detected_box_num,
                title=ai_title or None,
                category_room=ai_room or None,
                status="packing",
                is_fragile=ai_fragile,
                is_priority=ai_priority,
                location_name=ai_loc_name or None,
                position_hint=ai_pos or None,
                user_id=user_id,
            )
            box_id = int(created_box["id"])
            box_num_label = created_box["box_number"] or created_box["short_code"]

        scope = "box"
        added_items: list[dict[str, Any]] = []
        if raw_items:
            added_items = service.add_items_to_box(db, box_id, raw_items, default_source="ai")
        item_note = f"{len(added_items)} new item(s)" if added_items else "no new items"
        extra = " + transcript" if new_transcript else ""
        summary_parts.append(f"Cataloged Box #{box_num_label} ({item_note}{extra})")

    else:
        # Unassigned inbox photo/video where no box number was spoken or visible
        extra = "Transcribed & visually indexed" if new_transcript else "Visually indexed"
        summary_parts.append(f"{extra} (no box # detected — assign a box below)")

    ai_summary = "; ".join(summary_parts)[:400]
    now = datetime.now(UTC)
    updated = db.fetch_one(
        """
        UPDATE media_asset
        SET scope = %s,
            box_id = %s,
            location_id = %s,
            disposition_id = %s,
            caption = %s,
            transcript = %s,
            visual_notes = %s,
            ai_status = 'done',
            ai_summary = %s,
            ai_error = '',
            ai_analyzed_at = %s
        WHERE id = %s
        RETURNING *
        """,
        (
            scope,
            box_id,
            location_id,
            disposition_id,
            new_caption,
            new_transcript,
            new_visual_notes,
            ai_summary,
            now,
            media_id,
        ),
    )
    assert updated is not None
    kfs = db.fetch_all("SELECT * FROM media_keyframe WHERE media_id = %s ORDER BY frame_index ASC", (media_id,))
    formatted = service.format_media_row(updated, kfs)
    if box_id is not None:
        b_row = db.fetch_one("SELECT box_number, short_code FROM box WHERE id = %s", (box_id,))
        if b_row:
            formatted["box_number"] = b_row["box_number"]
            formatted["box_short_code"] = b_row["short_code"]
    return formatted


def analyze_media_asset(
    db: Database,
    storage: MediaStorage,
    settings: Settings,
    media_id: int,
    *,
    user_id: int | None = None,
    http_client: httpx.Client | None = None,
) -> dict[str, Any]:
    """Run full Gemini multimodal analysis on a stored media_asset and apply results to DB."""
    media = db.fetch_one("SELECT * FROM media_asset WHERE id = %s", (media_id,))
    if not media:
        raise AnalysisError(f"Media {media_id} not found.")

    def _set_stage(msg: str) -> None:
        db.execute(
            "UPDATE media_asset SET ai_status = 'processing', ai_summary = %s, ai_error = '' WHERE id = %s",
            (msg[:400], media_id),
        )

    is_video = str(media["media_kind"]) == "video"
    _set_stage(
        "Preparing compact video proxy for AI..." if is_video else "Preparing photo for AI..."
    )

    tmp_dir: Path | None = None
    try:
        file_path, mime_type, tmp_dir = _prepare_media_payload(storage, media)
        existing_box_num: int | None = None
        if media["box_id"] is not None:
            b = db.fetch_one("SELECT box_number FROM box WHERE id = %s", (media["box_id"],))
            if b and b["box_number"] is not None:
                existing_box_num = int(b["box_number"])

        loc_paths = list(service.location_path_map(db).values())
        prompt = _build_prompt(
            media_kind=str(media["media_kind"]),
            current_scope=str(media["scope"]),
            existing_box_number=existing_box_num,
            existing_locations=loc_paths,
            existing_caption=str(media.get("caption") or ""),
        )
        parsed = call_gemini_for_media(
            settings=settings,
            file_path=file_path,
            mime_type=mime_type,
            prompt=prompt,
            http_client=http_client,
            on_stage=_set_stage,
        )
        _set_stage("Saving box, items, transcript & visual notes...")
        return apply_analysis_to_media(db, media_id, parsed, user_id=user_id)
    except Exception as exc:  # noqa: BLE001
        err_text = str(exc).strip()[:400] or "AI analysis failed."
        log.warning("AI analysis failed for media %s: %s", media_id, err_text)
        db.execute(
            "UPDATE media_asset SET ai_status = 'error', ai_summary = '', ai_error = %s WHERE id = %s",
            (err_text, media_id),
        )
        raise AnalysisError(err_text) from exc
    finally:
        if tmp_dir is not None:
            shutil.rmtree(tmp_dir, ignore_errors=True)


def enqueue_media_analysis(
    *,
    executor: ThreadPoolExecutor | None,
    db: Database,
    storage: MediaStorage,
    settings: Settings,
    media_id: int,
    user_id: int | None = None,
) -> bool:
    """Queue asynchronous AI analysis for a media item if Gemini is configured."""
    if not settings.ai_enabled or executor is None:
        return False

    db.execute(
        "UPDATE media_asset SET ai_status = 'queued', ai_summary = 'Queued for AI analysis...', ai_error = '' WHERE id = %s",
        (media_id,),
    )

    def _run() -> None:
        try:
            analyze_media_asset(db, storage, settings, media_id, user_id=user_id)
        except Exception as exc:  # noqa: BLE001
            log.debug("Background AI analysis ended with error for media %s: %s", media_id, exc)

    executor.submit(_run)
    return True
