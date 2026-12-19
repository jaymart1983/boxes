"""Non-box disposition routes (donated, sold, trashed, loose in storage, with us)."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Query, status
from pydantic import BaseModel, Field

from moving.api import service
from moving.auth.deps import get_db, require_csrf, require_user
from moving.auth.sessions import UserSession
from moving.db import Database

router = APIRouter(prefix="/api/dispositions", tags=["dispositions"])


class DispositionCreate(BaseModel):
    name: str = Field(min_length=1, max_length=200)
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
        SELECT
            d.*,
            (SELECT id FROM media_asset m WHERE m.disposition_id = d.id AND m.thumb_path IS NOT NULL ORDER BY m.created_at DESC LIMIT 1) AS cover_media_id
        FROM disposition_item d
        WHERE {' AND '.join(clauses)}
        ORDER BY d.occurred_at DESC, d.id DESC
        LIMIT %s
        """,  # noqa: S608
        tuple(params),
    )
    paths = service.location_path_map(db)
    return {
        "dispositions": [
            {
                "id": int(r["id"]),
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
                "thumb_url": f"/api/media/{int(r['cover_media_id'])}/thumb" if r["cover_media_id"] else None,
            }
            for r in rows
        ]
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
            body.name.strip(),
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
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    deleted = db.execute("DELETE FROM disposition_item WHERE id = %s", (disposition_id,))
    if not deleted:
        raise HTTPException(status_code=404, detail="Disposition record not found.")
    return {"ok": True}
