"""Storage location hierarchy and wide storage-unit overview photo routes."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, status
from pydantic import BaseModel, Field

from moving.api import service
from moving.auth.deps import get_db, require_csrf, require_user
from moving.auth.sessions import UserSession
from moving.db import Database

router = APIRouter(prefix="/api/locations", tags=["locations"])


class LocationCreate(BaseModel):
    name: str = Field(min_length=1, max_length=120)
    parent_id: int | None = None
    description: str = Field(default="", max_length=1000)
    sort_order: int = 0


class LocationUpdate(BaseModel):
    name: str | None = Field(default=None, min_length=1, max_length=120)
    parent_id: int | None = None
    clear_parent: bool = False
    description: str | None = Field(default=None, max_length=1000)
    sort_order: int | None = None


class PhotoBoxTagInput(BaseModel):
    box_ref: str | int
    position_hint: str = ""
    detected_label: str = ""


class TagPhotoBoxesRequest(BaseModel):
    tags: list[PhotoBoxTagInput]
    update_box_location: bool = True


@router.get("")
def list_locations(
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    rows = db.fetch_all(
        """
        SELECT
            l.*,
            (SELECT count(*) FROM box b WHERE b.location_id = l.id) AS box_count,
            (SELECT count(*) FROM media_asset m WHERE m.location_id = l.id AND m.scope = 'location') AS photo_count
        FROM storage_location l
        ORDER BY l.sort_order ASC, l.name ASC
        """
    )
    paths = service.location_path_map(db)
    return {
        "locations": [
            {
                "id": int(r["id"]),
                "name": r["name"],
                "parent_id": r["parent_id"],
                "path": paths.get(int(r["id"]), r["name"]),
                "description": r["description"],
                "sort_order": int(r["sort_order"]),
                "box_count": int(r["box_count"]),
                "photo_count": int(r["photo_count"]),
            }
            for r in rows
        ]
    }


@router.post("", status_code=status.HTTP_201_CREATED)
def create_location(
    body: LocationCreate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    row = db.fetch_one(
        """
        INSERT INTO storage_location (name, parent_id, description, sort_order)
        VALUES (%s, %s, %s, %s)
        RETURNING *
        """,
        (body.name.strip(), body.parent_id, body.description.strip(), body.sort_order),
    )
    assert row is not None
    paths = service.location_path_map(db)
    return {
        "id": int(row["id"]),
        "name": row["name"],
        "parent_id": row["parent_id"],
        "path": paths.get(int(row["id"]), row["name"]),
        "description": row["description"],
        "sort_order": int(row["sort_order"]),
    }


@router.get("/{location_id}")
def get_location(
    location_id: int,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    row = db.fetch_one("SELECT * FROM storage_location WHERE id = %s", (location_id,))
    if not row:
        raise HTTPException(status_code=404, detail="Location not found.")
    paths = service.location_path_map(db)
    boxes = db.fetch_all(
        "SELECT id, box_number, short_code, title, status, position_hint FROM box WHERE location_id = %s ORDER BY box_number ASC NULLS LAST",
        (location_id,),
    )
    media_rows = db.fetch_all(
        "SELECT * FROM media_asset WHERE location_id = %s AND scope = 'location' ORDER BY created_at DESC, id DESC",
        (location_id,),
    )
    media_out = []
    for m in media_rows:
        mid = int(m["id"])
        tags = db.fetch_all(
            """
            SELECT t.id, t.box_id, t.position_hint, t.detected_label, b.box_number, b.short_code, b.title
            FROM location_photo_box_tag t
            JOIN box b ON b.id = t.box_id
            WHERE t.media_id = %s
            ORDER BY b.box_number ASC NULLS LAST
            """,
            (mid,),
        )
        formatted = service.format_media_row(m)
        formatted["box_tags"] = [
            {
                "id": int(t["id"]),
                "box_id": int(t["box_id"]),
                "box_number": t["box_number"],
                "short_code": t["short_code"],
                "title": t["title"],
                "position_hint": t["position_hint"],
                "detected_label": t["detected_label"],
            }
            for t in tags
        ]
        media_out.append(formatted)

    return {
        "id": int(row["id"]),
        "name": row["name"],
        "parent_id": row["parent_id"],
        "path": paths.get(int(row["id"]), row["name"]),
        "description": row["description"],
        "boxes": [dict(b) for b in boxes],
        "media": media_out,
    }


@router.patch("/{location_id}")
def update_location(
    location_id: int,
    body: LocationUpdate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    existing = db.fetch_one("SELECT * FROM storage_location WHERE id = %s", (location_id,))
    if not existing:
        raise HTTPException(status_code=404, detail="Location not found.")
    new_parent = None if body.clear_parent else (body.parent_id if body.parent_id is not None else existing["parent_id"])
    if new_parent == location_id:
        raise HTTPException(status_code=400, detail="Location cannot be its own parent.")
    updated = db.fetch_one(
        """
        UPDATE storage_location
        SET name = %s, parent_id = %s, description = %s, sort_order = %s, updated_at = %s
        WHERE id = %s
        RETURNING *
        """,
        (
            body.name.strip() if body.name is not None else existing["name"],
            new_parent,
            body.description.strip() if body.description is not None else existing["description"],
            body.sort_order if body.sort_order is not None else existing["sort_order"],
            datetime.now(UTC),
            location_id,
        ),
    )
    assert updated is not None
    paths = service.location_path_map(db)
    return {
        "id": int(updated["id"]),
        "name": updated["name"],
        "parent_id": updated["parent_id"],
        "path": paths.get(int(updated["id"]), updated["name"]),
        "description": updated["description"],
    }


@router.delete("/{location_id}")
def delete_location(
    location_id: int,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    deleted = db.execute("DELETE FROM storage_location WHERE id = %s", (location_id,))
    if not deleted:
        raise HTTPException(status_code=404, detail="Location not found.")
    return {"ok": True}


@router.post("/photos/{media_id}/tags")
def tag_location_photo_boxes(
    media_id: int,
    body: TagPhotoBoxesRequest,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    try:
        tags = service.tag_boxes_in_location_photo(
            db,
            media_id,
            [t.model_dump() for t in body.tags],
            update_box_location=body.update_box_location,
        )
    except ValueError as exc:
        raise HTTPException(status_code=404, detail=str(exc)) from exc
    return {"media_id": media_id, "tags": tags}
