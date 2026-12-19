"""Single-use pre-signed upload ticket endpoints (PUT raw bytes or POST multipart)."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter, Depends, File, HTTPException, Request, UploadFile, status

from moving.api import service
from moving.auth.crypto import keyed_hash
from moving.auth.deps import get_db, get_settings
from moving.config import Settings
from moving.db import Database
from moving.media.storage import MediaStorage

router = APIRouter(prefix="/api/uploads", tags=["uploads"])


def _claim_ticket(db: Database, settings: Settings, raw_token: str) -> dict[str, Any]:
    token_hash = keyed_hash(settings.session_key, raw_token, context=service.UPLOAD_TICKET_CTX)
    now = datetime.now(UTC)
    ticket = db.fetch_one(
        """
        UPDATE upload_ticket
        SET consumed_at = %s
        WHERE token_hash = %s
          AND consumed_at IS NULL
          AND expires_at > %s
        RETURNING *
        """,
        (now, token_hash, now),
    )
    if not ticket:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND,
            detail="Upload ticket is invalid, expired, or already used.",
        )
    return ticket


def _finalize_ticket_upload(
    db: Database,
    storage: MediaStorage,
    ticket: dict[str, Any],
    *,
    raw_bytes: bytes,
    filename: str,
    mime_type: str,
) -> dict[str, Any]:
    if not raw_bytes:
        raise HTTPException(status_code=400, detail="Empty upload body.")
    if len(raw_bytes) > int(ticket["max_bytes"]):
        raise HTTPException(status_code=413, detail="Uploaded file exceeds ticket max_bytes.")

    try:
        saved = service.store_local_media(
            db,
            storage,
            raw_bytes=raw_bytes,
            filename=filename or ticket["expected_filename"] or (
                "upload.mp4" if ticket["media_kind"] == "video" else "upload.jpg"
            ),
            mime_type=mime_type or (
                "video/mp4" if ticket["media_kind"] == "video" else "image/jpeg"
            ),
            media_kind=str(ticket["media_kind"]),
            scope=str(ticket["target_scope"]),
            box_id=ticket["box_id"],
            location_id=ticket["location_id"],
            disposition_id=ticket["disposition_id"],
            caption=str(ticket["caption"] or ""),
            transcript=str(ticket["transcript"] or ""),
            visual_notes=str(ticket["visual_notes"] or ""),
            external_source=ticket["external_source"],
            external_id=ticket["external_id"],
            external_url=ticket["external_url"],
            user_id=ticket["created_by_user_id"],
        )
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=400, detail=f"Failed to process uploaded file: {exc}") from exc

    db.execute(
        "UPDATE upload_ticket SET resulting_media_id = %s WHERE id = %s",
        (saved["id"], ticket["id"]),
    )
    db.audit(
        "ticket",
        str(ticket["id"]),
        "upload_ticket.completed",
        {"media_id": saved["id"], "media_kind": saved["media_kind"], "scope": saved["scope"]},
    )
    return {"ok": True, "ticket_id": int(ticket["id"]), "media": saved}


@router.put("/t/{token}", status_code=status.HTTP_201_CREATED)
async def upload_via_ticket_put(
    token: str,
    request: Request,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
) -> dict[str, Any]:
    ticket = _claim_ticket(db, settings, token)
    raw_bytes = await request.body()
    mime_type = (request.headers.get("content-type") or "").split(";", 1)[0].strip()
    filename = (request.headers.get("x-filename") or ticket["expected_filename"] or "").strip()
    return _finalize_ticket_upload(
        db,
        request.app.state.media_storage,
        ticket,
        raw_bytes=raw_bytes,
        filename=filename,
        mime_type=mime_type,
    )


@router.post("/t/{token}", status_code=status.HTTP_201_CREATED)
async def upload_via_ticket_post(
    token: str,
    request: Request,
    file: UploadFile = File(...),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
) -> dict[str, Any]:
    ticket = _claim_ticket(db, settings, token)
    raw_bytes = await file.read()
    return _finalize_ticket_upload(
        db,
        request.app.state.media_storage,
        ticket,
        raw_bytes=raw_bytes,
        filename=file.filename or ticket["expected_filename"] or "",
        mime_type=file.content_type or "",
    )
