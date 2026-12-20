"""Media upload, listing, reassignment, keyframe serving, and deletion routes."""

from __future__ import annotations

import json
import logging
import math
import shutil
import uuid
from pathlib import Path
from typing import Any

from fastapi import APIRouter, Depends, File, Form, HTTPException, Query, Request, UploadFile, status
from fastapi.responses import FileResponse, RedirectResponse
from pydantic import BaseModel, Field

from moving.api import service
from moving.auth.deps import get_db, get_optional_user, get_settings, require_csrf, require_user
from moving.auth.sessions import UserSession
from moving.config import Settings
from moving.db import Database
from moving.media.analyzer import AnalysisError, analyze_media_asset, enqueue_media_analysis
from moving.media.storage import MediaStorage

log = logging.getLogger("moving.media")

router = APIRouter(prefix="/api/media", tags=["media"])
share_router = APIRouter(tags=["share"])

DEFAULT_CHUNK_BYTES = 16 * 1024 * 1024
MAX_CHUNK_BYTES = 25 * 1024 * 1024
MAX_CHUNKS_PER_UPLOAD = 256

_DISPOSITION_DEFAULT_LABELS = {
    "donated": "Donated items",
    "sold": "Sold items",
    "trashed": "Trashed / recycled",
    "loose": "Loose in storage",
    "with_us": "Kept with us",
}


def _get_storage(request: Request) -> MediaStorage:
    return request.app.state.media_storage


def _get_executor(request: Request):
    return getattr(request.app.state, "ai_executor", None)


class ChunkUploadInit(BaseModel):
    filename: str = Field(default="upload.mp4", max_length=255)
    mime_type: str = Field(default="application/octet-stream", max_length=120)
    total_size: int = Field(ge=1)
    chunk_size: int = Field(default=DEFAULT_CHUNK_BYTES, ge=64 * 1024, le=MAX_CHUNK_BYTES)
    scope: str = Field(default="inbox")
    box_ref: str | None = None
    location_id: int | None = None
    disposition: str | None = None
    disposition_id: int | None = None
    caption: str = Field(default="", max_length=500)
    transcript: str = Field(default="", max_length=20000)
    visual_notes: str = Field(default="", max_length=20000)
    auto_analyze: bool = True


class MediaUpdate(BaseModel):
    scope: str | None = None
    box_ref: str | int | None = None
    location_id: int | None = None
    disposition_id: int | None = None
    caption: str | None = Field(default=None, max_length=500)
    transcript: str | None = Field(default=None, max_length=20000)
    visual_notes: str | None = Field(default=None, max_length=20000)


@router.get("")
def list_media(
    scope: str | None = Query(default=None),
    box_id: int | None = Query(default=None),
    location_id: int | None = Query(default=None),
    disposition_id: int | None = Query(default=None),
    media_kind: str | None = Query(default=None),
    limit: int = Query(default=60, ge=1, le=200),
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    clauses = ["1=1"]
    params: list[Any] = []
    if scope:
        clauses.append("m.scope = %s")
        params.append(scope)
    if box_id is not None:
        clauses.append("m.box_id = %s")
        params.append(box_id)
    if location_id is not None:
        clauses.append("m.location_id = %s")
        params.append(location_id)
    if disposition_id is not None:
        clauses.append("m.disposition_id = %s")
        params.append(disposition_id)
    if media_kind:
        clauses.append("m.media_kind = %s")
        params.append(media_kind)
    params.append(limit)

    rows = db.fetch_all(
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
        for kf in db.fetch_all(
            "SELECT * FROM media_keyframe WHERE media_id = ANY(%s) ORDER BY frame_index ASC",
            (ids,),
        ):
            kf_map[int(kf["media_id"])].append(kf)

    out = []
    for r in rows:
        item = service.format_media_row(r, kf_map.get(int(r["id"]), []))
        item["box_number"] = r["box_number"]
        item["box_short_code"] = r["short_code"]
        out.append(item)
    return {"media": out}


@router.get("/progress")
def get_ai_progress(
    limit: int = Query(default=60, ge=1, le=200),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    """Return live AI evaluation counts and recent video/photo processing jobs for the Progress tab."""
    count_rows = db.fetch_all(
        """
        SELECT ai_status, count(*) AS cnt
        FROM media_asset
        WHERE storage_mode = 'local'
        GROUP BY ai_status
        """
    )
    counts = {"none": 0, "queued": 0, "processing": 0, "done": 0, "error": 0}
    for r in count_rows:
        st = str(r["ai_status"] or "none")
        if st in counts:
            counts[st] = int(r["cnt"])
    active = counts["queued"] + counts["processing"]
    total = sum(counts.values())

    rows = db.fetch_all(
        """
        SELECT m.*, b.box_number, b.short_code, b.title AS box_title
        FROM media_asset m
        LEFT JOIN box b ON b.id = m.box_id
        WHERE m.storage_mode = 'local'
        ORDER BY
            CASE m.ai_status
                WHEN 'processing' THEN 0
                WHEN 'queued' THEN 1
                WHEN 'error' THEN 2
                ELSE 3
            END ASC,
            m.created_at DESC,
            m.id DESC
        LIMIT %s
        """,
        (limit,),
    )
    items = []
    for r in rows:
        item = service.format_media_row(r)
        item["box_number"] = r["box_number"]
        item["box_short_code"] = r["short_code"]
        item["box_title"] = r["box_title"] or ""
        items.append(item)

    return {
        "ai_enabled": settings.ai_enabled,
        "ai_model": settings.gemini_model if settings.ai_enabled else "",
        "counts": {
            "active": active,
            "queued": counts["queued"],
            "processing": counts["processing"],
            "done": counts["done"],
            "error": counts["error"],
            "pending": counts["none"],
            "total": total,
        },
        "items": items,
    }


@router.post("/analyze-pending")
def analyze_pending_media(
    request: Request,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Queue AI evaluation for all failed or unanalyzed local photos/videos."""
    if not settings.ai_enabled:
        raise HTTPException(
            status_code=400,
            detail="AI analysis is not configured yet (set GEMINI_API_KEY in the server environment).",
        )
    rows = db.fetch_all(
        """
        SELECT id FROM media_asset
        WHERE storage_mode = 'local' AND ai_status IN ('error', 'none')
        ORDER BY created_at DESC
        LIMIT 25
        """
    )
    queued_ids: list[int] = []
    for r in rows:
        mid = int(r["id"])
        if enqueue_media_analysis(
            executor=_get_executor(request),
            db=db,
            storage=_get_storage(request),
            settings=settings,
            media_id=mid,
            user_id=user.user_id,
        ):
            queued_ids.append(mid)
    return {"queued_count": len(queued_ids), "media_ids": queued_ids}


@router.post("/upload", status_code=status.HTTP_201_CREATED)
async def upload_media(
    request: Request,
    file: UploadFile = File(...),
    scope: str = Form(default="inbox"),
    box_ref: str | None = Form(default=None),
    location_id: int | None = Form(default=None),
    disposition_id: int | None = Form(default=None),
    caption: str = Form(default=""),
    transcript: str = Form(default=""),
    visual_notes: str = Form(default=""),
    auto_analyze: bool = Form(default=True),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    if scope not in service.VALID_SCOPES:
        raise HTTPException(status_code=400, detail="Invalid media scope.")

    raw_bytes = await file.read()
    if not raw_bytes:
        raise HTTPException(status_code=400, detail="Empty upload.")
    if len(raw_bytes) > settings.max_upload_bytes:
        raise HTTPException(status_code=413, detail="Uploaded file exceeds max allowed size.")

    ctype = (file.content_type or "").lower()
    fname = file.filename or "upload"
    is_video = ctype.startswith("video/") or fname.lower().endswith((".mp4", ".mov", ".webm", ".m4v", ".mkv"))
    media_kind = "video" if is_video else "photo"

    resolved_box_id: int | None = None
    if box_ref and box_ref.strip():
        box = service.resolve_box_row(db, box_ref.strip())
        if not box:
            raise HTTPException(status_code=404, detail="Target box not found.")
        resolved_box_id = int(box["id"])
        if scope == "inbox":
            scope = "box"

    try:
        saved = service.store_local_media(
            db,
            _get_storage(request),
            raw_bytes=raw_bytes,
            filename=fname,
            mime_type=ctype or ("video/mp4" if is_video else "image/jpeg"),
            media_kind=media_kind,
            scope=scope,
            box_id=resolved_box_id,
            location_id=location_id,
            disposition_id=disposition_id,
            caption=caption,
            transcript=transcript,
            visual_notes=visual_notes,
            user_id=user.user_id,
        )
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=400, detail=f"Could not process uploaded media: {exc}") from exc

    if auto_analyze and settings.ai_enabled and settings.ai_auto_analyze:
        if enqueue_media_analysis(
            executor=_get_executor(request),
            db=db,
            storage=_get_storage(request),
            settings=settings,
            media_id=int(saved["id"]),
            user_id=user.user_id,
        ):
            saved["ai_status"] = "queued"

    return {"media": saved}


def _load_chunk_meta(storage: MediaStorage, upload_id: str, user_id: int) -> tuple[Path, dict[str, Any]]:
    try:
        session_dir = storage.chunk_session_dir(upload_id)
    except ValueError as exc:
        raise HTTPException(status_code=400, detail="Invalid upload ID.") from exc
    meta_path = session_dir / "meta.json"
    if not meta_path.is_file():
        raise HTTPException(status_code=404, detail="Upload session not found or expired.")
    meta = json.loads(meta_path.read_text(encoding="utf-8"))
    if int(meta.get("user_id") or -1) != user_id:
        raise HTTPException(status_code=403, detail="Upload session belongs to another user.")
    return session_dir, meta


@router.post("/chunks/init", status_code=status.HTTP_201_CREATED)
def init_chunked_upload(
    body: ChunkUploadInit,
    request: Request,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Start a resumable chunked upload session (bypasses Cloudflare's 100MB single-request body limit)."""
    if body.total_size > settings.max_upload_bytes:
        max_mb = settings.max_upload_bytes // (1024 * 1024)
        raise HTTPException(status_code=413, detail=f"File exceeds max allowed size ({max_mb} MB).")

    scope = body.scope
    if body.disposition:
        if body.disposition not in service.VALID_DISPOSITIONS:
            raise HTTPException(status_code=400, detail="Invalid disposition type.")
        scope = "disposition"
    if scope not in service.VALID_SCOPES:
        raise HTTPException(status_code=400, detail="Invalid media scope.")

    resolved_box_id: int | None = None
    if body.box_ref and body.box_ref.strip():
        box = service.resolve_box_row(db, body.box_ref.strip())
        if not box:
            raise HTTPException(status_code=404, detail="Target box not found.")
        resolved_box_id = int(box["id"])
        if scope == "inbox":
            scope = "box"

    total_chunks = math.ceil(body.total_size / body.chunk_size)
    if total_chunks < 1 or total_chunks > MAX_CHUNKS_PER_UPLOAD:
        raise HTTPException(status_code=400, detail="Invalid chunk count for file size.")

    storage = _get_storage(request)
    storage.ensure_dirs()
    storage.cleanup_stale_chunks()

    upload_id = uuid.uuid4().hex
    session_dir = storage.chunk_session_dir(upload_id)
    session_dir.mkdir(parents=True, exist_ok=True)

    meta = {
        "upload_id": upload_id,
        "user_id": user.user_id,
        "filename": body.filename or "upload.mp4",
        "mime_type": (body.mime_type or "").lower(),
        "total_size": body.total_size,
        "chunk_size": body.chunk_size,
        "total_chunks": total_chunks,
        "scope": scope,
        "box_id": resolved_box_id,
        "location_id": body.location_id,
        "disposition": body.disposition,
        "disposition_id": body.disposition_id,
        "caption": body.caption,
        "transcript": body.transcript,
        "visual_notes": body.visual_notes,
        "auto_analyze": bool(body.auto_analyze),
    }
    (session_dir / "meta.json").write_text(json.dumps(meta), encoding="utf-8")
    return {
        "upload_id": upload_id,
        "chunk_size": body.chunk_size,
        "total_chunks": total_chunks,
    }


@router.put("/chunks/{upload_id}/{chunk_index}")
async def upload_chunk(
    upload_id: str,
    chunk_index: int,
    request: Request,
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Receive one raw binary chunk (idempotent for retries on flaky mobile networks)."""
    storage = _get_storage(request)
    session_dir, meta = _load_chunk_meta(storage, upload_id, user.user_id)
    total_chunks = int(meta["total_chunks"])
    chunk_size = int(meta["chunk_size"])
    if chunk_index < 0 or chunk_index >= total_chunks:
        raise HTTPException(status_code=400, detail="Chunk index out of range.")

    data = await request.body()
    if not data:
        raise HTTPException(status_code=400, detail="Empty chunk.")
    if len(data) > min(MAX_CHUNK_BYTES, chunk_size):
        raise HTTPException(status_code=413, detail="Chunk exceeds declared chunk_size.")

    part_path = session_dir / f"part-{chunk_index:06d}"
    tmp_path = session_dir / f"part-{chunk_index:06d}.tmp"
    tmp_path.write_bytes(data)
    tmp_path.replace(part_path)
    return {"ok": True, "chunk_index": chunk_index, "received_bytes": len(data)}


@router.post("/chunks/{upload_id}/complete", status_code=status.HTTP_201_CREATED)
def complete_chunked_upload(
    upload_id: str,
    request: Request,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Stream-assemble uploaded chunks on disk, run archival shrink + keyframe extraction, and enqueue AI."""
    storage = _get_storage(request)
    session_dir, meta = _load_chunk_meta(storage, upload_id, user.user_id)
    total_chunks = int(meta["total_chunks"])
    expected_size = int(meta["total_size"])

    part_paths = [session_dir / f"part-{i:06d}" for i in range(total_chunks)]
    missing = [i for i, p in enumerate(part_paths) if not p.is_file()]
    if missing:
        raise HTTPException(status_code=400, detail=f"Missing chunk(s): {missing[:10]}")

    fname = str(meta.get("filename") or "upload.mp4")
    ext = Path(fname).suffix.lstrip(".").lower() or "mp4"
    if not ext.isalnum() or len(ext) > 8:
        ext = "bin"
    assembled = session_dir / f"assembled.{ext}"

    created_disp_id: int | None = None
    try:
        written = 0
        with assembled.open("wb") as out_f:
            for p in part_paths:
                with p.open("rb") as in_f:
                    shutil.copyfileobj(in_f, out_f, length=1024 * 1024)
                written += p.stat().st_size
                p.unlink(missing_ok=True)

        if written != expected_size:
            raise HTTPException(
                status_code=400,
                detail=f"Assembled size mismatch ({written} != {expected_size}).",
            )
        if written > settings.max_upload_bytes:
            raise HTTPException(status_code=413, detail="Uploaded file exceeds max allowed size.")

        ctype = str(meta.get("mime_type") or "").lower()
        is_video = ctype.startswith("video/") or fname.lower().endswith((".mp4", ".mov", ".webm", ".m4v", ".mkv"))
        media_kind = "video" if is_video else "photo"
        scope = str(meta.get("scope") or "inbox")
        disposition_kind = meta.get("disposition")
        disposition_id = meta.get("disposition_id")
        caption = str(meta.get("caption") or "")

        disp_row = None
        if disposition_kind and disposition_id is None:
            label = _DISPOSITION_DEFAULT_LABELS.get(str(disposition_kind), str(disposition_kind).title())
            disp_row = db.fetch_one(
                """
                INSERT INTO disposition_item (name, disposition, notes, source, created_by_user_id)
                VALUES (%s, %s, %s, 'manual', %s)
                RETURNING *
                """,
                (label, str(disposition_kind), caption.strip(), user.user_id),
            )
            assert disp_row is not None
            disposition_id = int(disp_row["id"])
            created_disp_id = disposition_id
            scope = "disposition"
            if not caption.strip():
                caption = label

        try:
            saved = service.store_local_media_from_path(
                db,
                storage,
                src_path=assembled,
                filename=fname,
                mime_type=ctype or ("video/mp4" if is_video else "image/jpeg"),
                media_kind=media_kind,
                scope=scope,
                box_id=meta.get("box_id"),
                location_id=meta.get("location_id"),
                disposition_id=disposition_id,
                caption=caption,
                transcript=str(meta.get("transcript") or ""),
                visual_notes=str(meta.get("visual_notes") or ""),
                user_id=user.user_id,
            )
        except Exception as exc:  # noqa: BLE001
            if created_disp_id is not None:
                db.execute("DELETE FROM disposition_item WHERE id = %s", (created_disp_id,))
            raise HTTPException(status_code=400, detail=f"Could not process uploaded media: {exc}") from exc

        if meta.get("auto_analyze", True) and settings.ai_enabled and settings.ai_auto_analyze:
            if enqueue_media_analysis(
                executor=_get_executor(request),
                db=db,
                storage=storage,
                settings=settings,
                media_id=int(saved["id"]),
                user_id=user.user_id,
            ):
                saved["ai_status"] = "queued"

        if disp_row is not None:
            return {
                "media": saved,
                "disposition": {
                    "id": int(disp_row["id"]),
                    "name": disp_row["name"],
                    "disposition": disp_row["disposition"],
                    "notes": disp_row["notes"],
                    "occurred_at": disp_row["occurred_at"].isoformat(),
                    "thumb_url": saved.get("thumb_url"),
                    "media": [saved],
                },
            }
        return {"media": saved}
    finally:
        shutil.rmtree(session_dir, ignore_errors=True)


@router.delete("/chunks/{upload_id}")
def cancel_chunked_upload(
    upload_id: str,
    request: Request,
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Cancel an in-progress chunked upload and free staging disk space."""
    storage = _get_storage(request)
    session_dir, _ = _load_chunk_meta(storage, upload_id, user.user_id)
    shutil.rmtree(session_dir, ignore_errors=True)
    return {"ok": True}


@router.post("/{media_id}/analyze")
def trigger_media_analysis(
    media_id: int,
    request: Request,
    wait: bool = Query(default=False),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Run (or queue) server-side Gemini multimodal analysis for a photo or video."""
    if not settings.ai_enabled:
        raise HTTPException(
            status_code=400,
            detail="AI analysis is not configured yet (set GEMINI_API_KEY in the server environment).",
        )
    existing = db.fetch_one("SELECT id FROM media_asset WHERE id = %s", (media_id,))
    if not existing:
        raise HTTPException(status_code=404, detail="Media not found.")

    if wait:
        try:
            updated = analyze_media_asset(
                db,
                _get_storage(request),
                settings,
                media_id,
                user_id=user.user_id,
            )
        except AnalysisError as exc:
            raise HTTPException(status_code=502, detail=str(exc)) from exc
        return {"media": updated}

    enqueue_media_analysis(
        executor=_get_executor(request),
        db=db,
        storage=_get_storage(request),
        settings=settings,
        media_id=media_id,
        user_id=user.user_id,
    )
    return {"queued": True, "media_id": media_id, "ai_status": "queued"}


@share_router.post("/share-target")
async def pwa_share_target_fallback(
    request: Request,
    media: list[UploadFile] = File(default=[]),
    title: str = Form(default=""),
    text: str = Form(default=""),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession | None = Depends(get_optional_user),
) -> RedirectResponse:
    """Server-side fallback for PWA Web Share Target POSTs when the Service Worker is not yet active."""
    if user is None:
        return RedirectResponse(url="/inbox", status_code=status.HTTP_303_SEE_OTHER)

    note = " ".join(p.strip() for p in (title, text) if p and p.strip())[:500]
    uploaded = 0
    for f in media[:12]:
        raw = await f.read()
        if not raw or len(raw) > settings.max_upload_bytes:
            continue
        ctype = (f.content_type or "").lower()
        fname = f.filename or "shared_upload"
        is_video = ctype.startswith("video/") or fname.lower().endswith((".mp4", ".mov", ".webm", ".m4v", ".mkv"))
        try:
            saved = service.store_local_media(
                db,
                _get_storage(request),
                raw_bytes=raw,
                filename=fname,
                mime_type=ctype or ("video/mp4" if is_video else "image/jpeg"),
                media_kind="video" if is_video else "photo",
                scope="inbox",
                caption=note,
                user_id=user.user_id,
            )
            uploaded += 1
            if settings.ai_enabled and settings.ai_auto_analyze:
                enqueue_media_analysis(
                    executor=_get_executor(request),
                    db=db,
                    storage=_get_storage(request),
                    settings=settings,
                    media_id=int(saved["id"]),
                    user_id=user.user_id,
                )
        except Exception as exc:  # noqa: BLE001
            import logging

            logging.getLogger("moving.media").warning("Share target file skipped: %s", exc)
            continue

    target = f"/inbox?uploaded={uploaded}" if uploaded else "/inbox"
    return RedirectResponse(url=target, status_code=status.HTTP_303_SEE_OTHER)


@router.patch("/{media_id}")
def update_media(
    media_id: int,
    body: MediaUpdate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    existing = db.fetch_one("SELECT * FROM media_asset WHERE id = %s", (media_id,))
    if not existing:
        raise HTTPException(status_code=404, detail="Media not found.")

    scope = body.scope if body.scope is not None else existing["scope"]
    if scope not in service.VALID_SCOPES:
        raise HTTPException(status_code=400, detail="Invalid scope.")

    box_id = existing["box_id"]
    if body.box_ref is not None:
        box = service.resolve_box_row(db, body.box_ref)
        if not box:
            raise HTTPException(status_code=404, detail="Box not found.")
        box_id = int(box["id"])
        scope = "box"

    location_id = body.location_id if body.location_id is not None else existing["location_id"]
    if body.location_id is not None and body.box_ref is None and body.scope is None:
        scope = "location"
        box_id = None

    disposition_id = body.disposition_id if body.disposition_id is not None else existing["disposition_id"]
    if body.disposition_id is not None and body.box_ref is None and body.scope is None:
        scope = "disposition"
        box_id = None

    updated = db.fetch_one(
        """
        UPDATE media_asset
        SET scope = %s, box_id = %s, location_id = %s, disposition_id = %s,
            caption = %s, transcript = %s, visual_notes = %s
        WHERE id = %s
        RETURNING *
        """,
        (
            scope,
            box_id,
            location_id,
            disposition_id,
            body.caption.strip() if body.caption is not None else existing["caption"],
            body.transcript.strip() if body.transcript is not None else existing["transcript"],
            body.visual_notes.strip() if body.visual_notes is not None else existing["visual_notes"],
            media_id,
        ),
    )
    assert updated is not None
    kfs = db.fetch_all("SELECT * FROM media_keyframe WHERE media_id = %s ORDER BY frame_index ASC", (media_id,))
    return {"media": service.format_media_row(updated, kfs)}


@router.delete("/{media_id}")
def delete_media(
    media_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    row = db.fetch_one("SELECT * FROM media_asset WHERE id = %s", (media_id,))
    if not row:
        raise HTTPException(status_code=404, detail="Media not found.")
    kfs = db.fetch_all("SELECT rel_path, thumb_path FROM media_keyframe WHERE media_id = %s", (media_id,))
    db.execute("DELETE FROM media_asset WHERE id = %s", (media_id,))

    storage = _get_storage(request)
    storage.delete_rel(row.get("rel_path"))
    storage.delete_rel(row.get("medium_path"))
    storage.delete_rel(row.get("thumb_path"))
    for kf in kfs:
        storage.delete_rel(kf.get("rel_path"))
        storage.delete_rel(kf.get("thumb_path"))
    return {"ok": True}


def _serve_local_path(request: Request, rel_path: str | None, media_type: str | None = None) -> FileResponse:
    if not rel_path:
        raise HTTPException(status_code=404, detail="File not available.")
    storage = _get_storage(request)
    try:
        full = storage.resolve_rel(rel_path)
    except ValueError as exc:
        raise HTTPException(status_code=404, detail="File not available.") from exc
    if not full.is_file():
        raise HTTPException(status_code=404, detail="File missing on disk.")
    return FileResponse(
        path=full,
        media_type=media_type or "application/octet-stream",
        headers={"Cache-Control": "private, max-age=86400"},
    )


@router.get("/{media_id}/file")
def get_media_file(
    media_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> FileResponse:
    row = db.fetch_one("SELECT rel_path, mime_type FROM media_asset WHERE id = %s", (media_id,))
    if not row:
        raise HTTPException(status_code=404, detail="Media not found.")
    return _serve_local_path(request, row["rel_path"], row["mime_type"] or None)


@router.get("/{media_id}/medium")
def get_media_medium(
    media_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> FileResponse:
    row = db.fetch_one("SELECT medium_path, rel_path FROM media_asset WHERE id = %s", (media_id,))
    if not row:
        raise HTTPException(status_code=404, detail="Media not found.")
    return _serve_local_path(request, row["medium_path"] or row["rel_path"], "image/jpeg")


@router.get("/{media_id}/thumb")
def get_media_thumb(
    media_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> FileResponse:
    row = db.fetch_one("SELECT thumb_path FROM media_asset WHERE id = %s", (media_id,))
    if not row:
        raise HTTPException(status_code=404, detail="Media not found.")
    return _serve_local_path(request, row["thumb_path"], "image/jpeg")


@router.get("/{media_id}/keyframes/{keyframe_id}")
def get_keyframe_image(
    media_id: int,
    keyframe_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> FileResponse:
    row = db.fetch_one(
        "SELECT rel_path FROM media_keyframe WHERE id = %s AND media_id = %s",
        (keyframe_id, media_id),
    )
    if not row:
        raise HTTPException(status_code=404, detail="Keyframe not found.")
    return _serve_local_path(request, row["rel_path"], "image/jpeg")


@router.get("/{media_id}/keyframes/{keyframe_id}/thumb")
def get_keyframe_thumb(
    media_id: int,
    keyframe_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> FileResponse:
    row = db.fetch_one(
        "SELECT thumb_path FROM media_keyframe WHERE id = %s AND media_id = %s",
        (keyframe_id, media_id),
    )
    if not row:
        raise HTTPException(status_code=404, detail="Keyframe not found.")
    return _serve_local_path(request, row["thumb_path"], "image/jpeg")
