"""Picture-driven non-box disposition routes (donated, sold, trashed, loose, with us)."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter, Depends, File, Form, HTTPException, Query, Request, UploadFile, status
from pydantic import BaseModel, Field

from moving.api import service
from moving.auth.deps import get_db, get_settings, require_csrf, require_user
from moving.auth.sessions import UserSession
from moving.config import Settings
from moving.db import Database
from moving.media.storage import MediaStorage

router = APIRouter(prefix="/api/dispositions", tags=["dispositions"])


def _get_storage(request: Request) -> MediaStorage:
    return request.app.state.media_storage


class DispositionCreate(BaseModel):
    name: str = Field(default="", max_length=200)
    disposition: str = Field(default="donated")
    location_id: int | None = None
    location_name: str | None = None
    color_details: str = Field(default="", max_length=200)
    recipient_or_buyer: str = Field(default="", max_length=200)
    price_cents: int | None = Field(default=None, ge=0)
    notes: str = Field(default="", max_length=2000)


class DispositionUpdate(BaseModel):
    name: str | None = Field(default=None, min_length=1, max_length=200)
    disposition: str | None = None
    location_id: int | None = None
    clear_location: bool = False
    color_details: str | None = Field(default=None, max_length=200)
    recipient_or_buyer: str | None = Field(default=None, max_length=200)
    price_cents: int | None = Field(default=None, ge=0)
    notes: str | None = Field(default=None, max_length=2000)


_DEFAULT_LABELS = {
    "donated": "Donated items",
    "sold": "Sold items",
    "trashed": "Trashed / recycled",
    "loose": "Loose in storage",
    "with_us": "Kept with us",
}


@router.get("")
def list_dispositions(
    disposition: str | None = Query(default=None),
    limit: int = Query(default=100, ge=1, le=500),
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    clauses = ["1=1"]
    params: list[Any] = []
    if disposition:
        clauses.append("d.disposition = %s")
        params.append(disposition)
    params.append(limit)
    rows = db.fetch_all(
        f"""
        SELECT d.*
        FROM disposition_item d
        WHERE {' AND '.join(clauses)}
        ORDER BY d.occurred_at DESC, d.id DESC
        LIMIT %s
        """,  # noqa: S608
        tuple(params),
    )
    ids = [int(r["id"]) for r in rows]
    media_by_disp: dict[int, list[dict[str, Any]]] = {did: [] for did in ids}
    if ids:
        m_rows = db.fetch_all(
            """
            SELECT * FROM media_asset
            WHERE disposition_id = ANY(%s)
            ORDER BY created_at DESC, id DESC
            """,
            (ids,),
        )
        for m in m_rows:
            did = int(m["disposition_id"])
            media_by_disp[did].append(service.format_media_row(m))

    paths = service.location_path_map(db)
    out = []
    for r in rows:
        did = int(r["id"])
        attached = media_by_disp.get(did, [])
        cover_thumb = next((m["thumb_url"] for m in attached if m.get("thumb_url")), None)
        out.append(
            {
                "id": did,
                "name": r["name"],
                "disposition": r["disposition"],
                "location_id": r["location_id"],
                "location_path": paths.get(int(r["location_id"]), "") if r["location_id"] else "",
                "color_details": r["color_details"],
                "recipient_or_buyer": r["recipient_or_buyer"],
                "price_cents": r["price_cents"],
                "notes": r["notes"],
                "source": r["source"],
                "occurred_at": r["occurred_at"].isoformat(),
                "thumb_url": cover_thumb,
                "media": attached,
            }
        )
    return {"dispositions": out}


@router.post("/snap", status_code=status.HTTP_201_CREATED)
async def snap_disposition_media(
    request: Request,
    file: UploadFile = File(...),
    disposition: str = Form(default="donated"),
    name: str = Form(default=""),
    notes: str = Form(default=""),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """1-tap picture/video capture for Donated or Sold items with zero required text fields."""
    if disposition not in service.VALID_DISPOSITIONS:
        raise HTTPException(status_code=400, detail="Invalid disposition type.")

    raw_bytes = await file.read()
    if not raw_bytes:
        raise HTTPException(status_code=400, detail="Empty upload.")
    if len(raw_bytes) > settings.max_upload_bytes:
        raise HTTPException(status_code=413, detail="Uploaded file exceeds max allowed size.")

    label = name.strip() or _DEFAULT_LABELS.get(disposition, disposition.title())
    disp_row = db.fetch_one(
        """
        INSERT INTO disposition_item (name, disposition, notes, source, created_by_user_id)
        VALUES (%s, %s, %s, 'manual', %s)
        RETURNING *
        """,
        (label, disposition, notes.strip(), user.user_id),
    )
    assert disp_row is not None
    disp_id = int(disp_row["id"])

    ctype = (file.content_type or "").lower()
    fname = file.filename or "snap.jpg"
    is_video = ctype.startswith("video/") or fname.lower().endswith((".mp4", ".mov", ".webm", ".m4v", ".mkv"))
    media_kind = "video" if is_video else "photo"

    try:
        saved_media = service.store_local_media(
            db,
            _get_storage(request),
            raw_bytes=raw_bytes,
            filename=fname,
            mime_type=ctype or ("video/mp4" if is_video else "image/jpeg"),
            media_kind=media_kind,
            scope="disposition",
            disposition_id=disp_id,
            caption=notes.strip() or label,
            user_id=user.user_id,
        )
    except Exception as exc:  # noqa: BLE001
        db.execute("DELETE FROM disposition_item WHERE id = %s", (disp_id,))
        raise HTTPException(status_code=400, detail=f"Could not process uploaded media: {exc}") from exc

    if settings.ai_enabled and settings.ai_auto_analyze:
        from moving.media.analyzer import enqueue_media_analysis

        if enqueue_media_analysis(
            executor=getattr(request.app.state, "ai_executor", None),
            db=db,
            storage=_get_storage(request),
            settings=settings,
            media_id=int(saved_media["id"]),
            user_id=user.user_id,
        ):
            saved_media["ai_status"] = "queued"

    return {
        "disposition": {
            "id": disp_id,
            "name": disp_row["name"],
            "disposition": disp_row["disposition"],
            "notes": disp_row["notes"],
            "occurred_at": disp_row["occurred_at"].isoformat(),
            "thumb_url": saved_media.get("thumb_url"),
            "media": [saved_media],
        }
    }


@router.post("", status_code=status.HTTP_201_CREATED)
def create_disposition(
    body: DispositionCreate,
    db: Database = Depends(get_db),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    if body.disposition not in service.VALID_DISPOSITIONS:
        raise HTTPException(status_code=400, detail="Invalid disposition type.")
    loc_id = body.location_id
    if loc_id is None and body.location_name and body.location_name.strip():
        loc = service.resolve_or_create_location(db, body.location_name.strip())
        loc_id = int(loc["id"])
    label = body.name.strip() or _DEFAULT_LABELS.get(body.disposition, body.disposition.title())
    row = db.fetch_one(
        """
        INSERT INTO disposition_item (
            name, disposition, location_id, color_details, recipient_or_buyer,
            price_cents, notes, source, created_by_user_id
        )
        VALUES (%s, %s, %s, %s, %s, %s, %s, 'manual', %s)
        RETURNING *
        """,
        (
            label,
            body.disposition,
            loc_id,
            body.color_details.strip(),
            body.recipient_or_buyer.strip(),
            body.price_cents,
            body.notes.strip(),
            user.user_id,
        ),
    )
    assert row is not None
    return {
        "id": int(row["id"]),
        "name": row["name"],
        "disposition": row["disposition"],
        "location_id": row["location_id"],
        "color_details": row["color_details"],
        "recipient_or_buyer": row["recipient_or_buyer"],
        "price_cents": row["price_cents"],
        "notes": row["notes"],
        "occurred_at": row["occurred_at"].isoformat(),
        "media": [],
    }


@router.patch("/{disposition_id}")
def update_disposition(
    disposition_id: int,
    body: DispositionUpdate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    existing = db.fetch_one("SELECT * FROM disposition_item WHERE id = %s", (disposition_id,))
    if not existing:
        raise HTTPException(status_code=404, detail="Disposition record not found.")
    if body.disposition is not None and body.disposition not in service.VALID_DISPOSITIONS:
        raise HTTPException(status_code=400, detail="Invalid disposition type.")
    new_loc = None if body.clear_location else (body.location_id if body.location_id is not None else existing["location_id"])
    updated = db.fetch_one(
        """
        UPDATE disposition_item
        SET name = %s, disposition = %s, location_id = %s, color_details = %s,
            recipient_or_buyer = %s, price_cents = %s, notes = %s, updated_at = %s
        WHERE id = %s
        RETURNING *
        """,
        (
            body.name.strip() if body.name is not None else existing["name"],
            body.disposition if body.disposition is not None else existing["disposition"],
            new_loc,
            body.color_details.strip() if body.color_details is not None else existing["color_details"],
            body.recipient_or_buyer.strip() if body.recipient_or_buyer is not None else existing["recipient_or_buyer"],
            body.price_cents if body.price_cents is not None else existing["price_cents"],
            body.notes.strip() if body.notes is not None else existing["notes"],
            datetime.now(UTC),
            disposition_id,
        ),
    )
    assert updated is not None
    return dict(updated)


@router.delete("/{disposition_id}")
def delete_disposition(
    disposition_id: int,
    request: Request,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    media_rows = db.fetch_all(
        "SELECT id, rel_path, medium_path, thumb_path FROM media_asset WHERE disposition_id = %s",
        (disposition_id,),
    )
    m_ids = [int(m["id"]) for m in media_rows]
    kf_rows = (
        db.fetch_all("SELECT rel_path, thumb_path FROM media_keyframe WHERE media_id = ANY(%s)", (m_ids,))
        if m_ids
        else []
    )
    if m_ids:
        db.execute("DELETE FROM media_asset WHERE id = ANY(%s)", (m_ids,))

    deleted = db.execute("DELETE FROM disposition_item WHERE id = %s", (disposition_id,))
    if not deleted:
        raise HTTPException(status_code=404, detail="Disposition record not found.")

    storage = _get_storage(request)
    for m in media_rows:
        storage.delete_rel(m.get("rel_path"))
        storage.delete_rel(m.get("medium_path"))
        storage.delete_rel(m.get("thumb_path"))
    for kf in kf_rows:
        storage.delete_rel(kf.get("rel_path"))
        storage.delete_rel(kf.get("thumb_path"))
    return {"ok": True}
