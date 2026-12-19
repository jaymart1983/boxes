"""Box, pre-printed QR/NFC tag, and box-item CRUD routes."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Query, status
from pydantic import BaseModel, Field

from moving.api import service
from moving.auth.deps import get_db, require_csrf, require_user
from moving.auth.sessions import UserSession
from moving.db import Database

router = APIRouter(prefix="/api/boxes", tags=["boxes"])


class BoxCreate(BaseModel):
    box_number: int | None = Field(default=None, ge=1)
    short_code: str | None = Field(default=None, max_length=24)
    title: str = Field(default="", max_length=200)
    category_room: str = Field(default="", max_length=100)
    status: str = Field(default="packing")
    is_fragile: bool = False
    is_priority: bool = False
    location_id: int | None = None
    location_name: str | None = None
    position_hint: str = Field(default="", max_length=300)
    notes: str = Field(default="", max_length=4000)


class BoxUpdate(BaseModel):
    box_number: int | None = Field(default=None, ge=1)
    title: str | None = Field(default=None, max_length=200)
    category_room: str | None = Field(default=None, max_length=100)
    status: str | None = None
    is_fragile: bool | None = None
    is_priority: bool | None = None
    location_id: int | None = None
    clear_location: bool = False
    position_hint: str | None = Field(default=None, max_length=300)
    notes: str | None = Field(default=None, max_length=4000)


class BatchTagRequest(BaseModel):
    count: int = Field(default=12, ge=1, le=60)
    assign_numbers: bool = False


class BoxItemCreate(BaseModel):
    name: str = Field(min_length=1, max_length=200)
    quantity: int = Field(default=1, ge=1, le=999)
    color_details: str = Field(default="", max_length=200)
    category: str = Field(default="", max_length=100)
    notes: str = Field(default="", max_length=1000)
    source: str = Field(default="manual")


class BoxItemUpdate(BaseModel):
    name: str | None = Field(default=None, min_length=1, max_length=200)
    quantity: int | None = Field(default=None, ge=1, le=999)
    color_details: str | None = Field(default=None, max_length=200)
    category: str | None = Field(default=None, max_length=100)
    notes: str | None = Field(default=None, max_length=1000)


@router.get("")
def list_boxes(
    status_filter: str | None = Query(default=None, alias="status"),
    location_id: int | None = Query(default=None),
    category_room: str | None = Query(default=None),
    include_unassigned: bool = Query(default=False),
    limit: int = Query(default=100, ge=1, le=500),
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    clauses = ["1=1"]
    params: list[Any] = []
    if not include_unassigned and not status_filter:
        clauses.append("b.status <> 'unassigned'")
    if status_filter:
        clauses.append("b.status = %s")
        params.append(status_filter)
    if location_id is not None:
        clauses.append("b.location_id = %s")
        params.append(location_id)
    if category_room:
        clauses.append("lower(b.category_room) = lower(%s)")
        params.append(category_room.strip())
    params.append(limit)

    rows = db.fetch_all(
        f"""
        SELECT
            b.*,
            (SELECT count(*) FROM box_item i WHERE i.box_id = b.id) AS item_count,
            (SELECT count(*) FROM media_asset m WHERE m.box_id = b.id) AS media_count,
            (SELECT id FROM media_asset m2 WHERE m2.box_id = b.id AND m2.thumb_path IS NOT NULL ORDER BY m2.created_at DESC LIMIT 1) AS cover_media_id
        FROM box b
        WHERE {' AND '.join(clauses)}
        ORDER BY b.box_number ASC NULLS LAST, b.id DESC
        LIMIT %s
        """,  # noqa: S608
        tuple(params),
    )
    loc_paths = service.location_path_map(db)
    return {
        "boxes": [
            {
                "id": int(r["id"]),
                "box_number": r["box_number"],
                "short_code": r["short_code"],
                "title": r["title"],
                "category_room": r["category_room"],
                "status": r["status"],
                "is_fragile": bool(r["is_fragile"]),
                "is_priority": bool(r["is_priority"]),
                "location_id": r["location_id"],
                "location_path": loc_paths.get(int(r["location_id"]), "") if r["location_id"] else "",
                "position_hint": r["position_hint"],
                "item_count": int(r["item_count"]),
                "media_count": int(r["media_count"]),
                "thumb_url": f"/api/media/{int(r['cover_media_id'])}/thumb" if r["cover_media_id"] else None,
                "updated_at": r["updated_at"].isoformat(),
            }
            for r in rows
        ]
    }


@router.post("", status_code=status.HTTP_201_CREATED)
def create_box(
    body: BoxCreate,
    db: Database = Depends(get_db),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    if body.box_number is not None:
        if db.fetch_one("SELECT 1 FROM box WHERE box_number = %s", (body.box_number,)):
            raise HTTPException(status_code=409, detail=f"Box #{body.box_number} already exists.")
    try:
        row = service.upsert_box_record(
            db,
            box_number=body.box_number,
            short_code=body.short_code,
            title=body.title,
            category_room=body.category_room,
            status=body.status,
            is_fragile=body.is_fragile,
            is_priority=body.is_priority,
            location_id=body.location_id,
            location_name=body.location_name,
            position_hint=body.position_hint,
            notes=body.notes,
            user_id=user.user_id,
        )
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc
    detail = service.get_box_detail(db, int(row["id"]))
    assert detail is not None
    return detail


@router.post("/tags/batch", status_code=status.HTTP_201_CREATED)
def create_tag_batch(
    body: BatchTagRequest,
    db: Database = Depends(get_db),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    """Generate a batch of pre-printed QR/NFC tags (optionally pre-numbered or unassigned)."""
    created = []
    start_num = service.next_box_number(db) if body.assign_numbers else None
    for i in range(body.count):
        code = service.unique_short_code(db)
        num = (start_num + i) if start_num is not None else None
        row = db.fetch_one(
            """
            INSERT INTO box (box_number, short_code, status, created_by_user_id)
            VALUES (%s, %s, %s, %s)
            RETURNING id, box_number, short_code, status
            """,
            (num, code, "packing" if num is not None else "unassigned", user.user_id),
        )
        if row:
            created.append(dict(row))
    return {"tags": created}


@router.get("/{ref}")
def get_box(
    ref: str,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    row = service.resolve_box_row(db, ref)
    if not row:
        raise HTTPException(status_code=404, detail="Box or tag not found.")
    detail = service.get_box_detail(db, int(row["id"]))
    assert detail is not None
    return detail


@router.patch("/{ref}")
def update_box(
    ref: str,
    body: BoxUpdate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    existing = service.resolve_box_row(db, ref)
    if not existing:
        raise HTTPException(status_code=404, detail="Box not found.")
    if body.status is not None and body.status not in service.VALID_BOX_STATUSES:
        raise HTTPException(status_code=400, detail="Invalid box status.")
    if body.box_number is not None and body.box_number != existing["box_number"]:
        conflict = db.fetch_one("SELECT id FROM box WHERE box_number = %s", (body.box_number,))
        if conflict and int(conflict["id"]) != int(existing["id"]):
            raise HTTPException(status_code=409, detail=f"Box #{body.box_number} already exists.")

    new_loc = None if body.clear_location else (body.location_id if body.location_id is not None else existing["location_id"])
    new_num = body.box_number if body.box_number is not None else existing["box_number"]
    new_status = body.status if body.status is not None else existing["status"]
    if new_num is not None and new_status == "unassigned":
        new_status = "packing"

    db.execute(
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
        """,
        (
            new_num,
            body.title.strip() if body.title is not None else existing["title"],
            body.category_room.strip() if body.category_room is not None else existing["category_room"],
            new_status,
            body.is_fragile if body.is_fragile is not None else existing["is_fragile"],
            body.is_priority if body.is_priority is not None else existing["is_priority"],
            new_loc,
            body.position_hint.strip() if body.position_hint is not None else existing["position_hint"],
            body.notes.strip() if body.notes is not None else existing["notes"],
            datetime.now(UTC),
            existing["id"],
        ),
    )
    detail = service.get_box_detail(db, int(existing["id"]))
    assert detail is not None
    return detail


@router.delete("/{ref}")
def delete_box(
    ref: str,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    existing = service.resolve_box_row(db, ref)
    if not existing:
        raise HTTPException(status_code=404, detail="Box not found.")
    db.execute("DELETE FROM box WHERE id = %s", (existing["id"],))
    return {"ok": True}


@router.post("/{ref}/items", status_code=status.HTTP_201_CREATED)
def add_box_item(
    ref: str,
    body: BoxItemCreate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    box = service.resolve_box_row(db, ref)
    if not box:
        raise HTTPException(status_code=404, detail="Box not found.")
    created = service.add_items_to_box(db, int(box["id"]), [body.model_dump()], default_source="manual")
    return {"item": dict(created[0])}


@router.patch("/{ref}/items/{item_id}")
def update_box_item(
    ref: str,
    item_id: int,
    body: BoxItemUpdate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    box = service.resolve_box_row(db, ref)
    if not box:
        raise HTTPException(status_code=404, detail="Box not found.")
    existing = db.fetch_one(
        "SELECT * FROM box_item WHERE id = %s AND box_id = %s",
        (item_id, box["id"]),
    )
    if not existing:
        raise HTTPException(status_code=404, detail="Item not found.")
    updated = db.fetch_one(
        """
        UPDATE box_item
        SET name = %s, quantity = %s, color_details = %s, category = %s, notes = %s, updated_at = %s
        WHERE id = %s
        RETURNING *
        """,
        (
            body.name.strip() if body.name is not None else existing["name"],
            body.quantity if body.quantity is not None else existing["quantity"],
            body.color_details.strip() if body.color_details is not None else existing["color_details"],
            body.category.strip() if body.category is not None else existing["category"],
            body.notes.strip() if body.notes is not None else existing["notes"],
            datetime.now(UTC),
            item_id,
        ),
    )
    assert updated is not None
    return {"item": dict(updated)}


@router.delete("/{ref}/items/{item_id}")
def delete_box_item(
    ref: str,
    item_id: int,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    box = service.resolve_box_row(db, ref)
    if not box:
        raise HTTPException(status_code=404, detail="Box not found.")
    deleted = db.execute("DELETE FROM box_item WHERE id = %s AND box_id = %s", (item_id, box["id"]))
    if not deleted:
        raise HTTPException(status_code=404, detail="Item not found.")
    return {"ok": True}
