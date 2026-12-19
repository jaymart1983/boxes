"""Storage location hierarchy, nearby facility lookup, and wide storage-unit overview photo routes."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Query, status
from pydantic import BaseModel, Field

from moving.api import places, service
from moving.auth.deps import get_db, get_settings, require_csrf, require_user
from moving.auth.sessions import UserSession
from moving.config import Settings
from moving.db import Database

router = APIRouter(prefix="/api/locations", tags=["locations"])


class LocationCreate(BaseModel):
    name: str = Field(min_length=1, max_length=160)
    parent_id: int | None = None
    description: str = Field(default="", max_length=1000)
    sort_order: int = 0
    address: str = Field(default="", max_length=300)
    phone: str = Field(default="", max_length=80)
    unit_number: str = Field(default="", max_length=80)
    gate_code: str = Field(default="", max_length=80)
    hours: str = Field(default="", max_length=300)
    website: str = Field(default="", max_length=400)
    latitude: float | None = Field(default=None, ge=-90.0, le=90.0)
    longitude: float | None = Field(default=None, ge=-180.0, le=180.0)
    place_id: str = Field(default="", max_length=200)


class LocationUpdate(BaseModel):
    name: str | None = Field(default=None, min_length=1, max_length=160)
    parent_id: int | None = None
    clear_parent: bool = False
    description: str | None = Field(default=None, max_length=1000)
    sort_order: int | None = None
    address: str | None = Field(default=None, max_length=300)
    phone: str | None = Field(default=None, max_length=80)
    unit_number: str | None = Field(default=None, max_length=80)
    gate_code: str | None = Field(default=None, max_length=80)
    hours: str | None = Field(default=None, max_length=300)
    website: str | None = Field(default=None, max_length=400)
    latitude: float | None = Field(default=None, ge=-90.0, le=90.0)
    longitude: float | None = Field(default=None, ge=-180.0, le=180.0)
    clear_coords: bool = False
    place_id: str | None = Field(default=None, max_length=200)


class PhotoBoxTagInput(BaseModel):
    box_ref: str | int
    position_hint: str = ""
    detected_label: str = ""


class TagPhotoBoxesRequest(BaseModel):
    tags: list[PhotoBoxTagInput]
    update_box_location: bool = True


def _format_location(row: dict[str, Any], paths: dict[int, str]) -> dict[str, Any]:
    lid = int(row["id"])
    out: dict[str, Any] = {
        "id": lid,
        "name": row["name"],
        "parent_id": row["parent_id"],
        "path": paths.get(lid, row["name"]),
        "description": row["description"],
        "sort_order": int(row["sort_order"]),
        "address": row.get("address", ""),
        "phone": row.get("phone", ""),
        "unit_number": row.get("unit_number", ""),
        "gate_code": row.get("gate_code", ""),
        "hours": row.get("hours", ""),
        "website": row.get("website", ""),
        "latitude": row.get("latitude"),
        "longitude": row.get("longitude"),
        "place_id": row.get("place_id", ""),
    }
    if "box_count" in row:
        out["box_count"] = int(row["box_count"])
    if "photo_count" in row:
        out["photo_count"] = int(row["photo_count"])
    return out


@router.get("/place-search")
async def place_search(
    q: str = Query(min_length=2, max_length=160),
    lat: float | None = Query(default=None, ge=-90.0, le=90.0),
    lon: float | None = Query(default=None, ge=-180.0, le=180.0),
    limit: int = Query(default=8, ge=1, le=15),
    settings: Settings = Depends(get_settings),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    """Find the closest matching storage facility by name using the phone's GPS coordinates."""
    try:
        matches = await places.search_nearby_places(
            q,
            lat=lat,
            lon=lon,
            limit=limit,
            google_places_api_key=settings.google_places_api_key,
        )
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=502, detail=f"Place lookup failed: {exc}") from exc
    return {"query": q, "results": matches}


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
    return {"locations": [_format_location(r, paths) for r in rows]}


@router.post("", status_code=status.HTTP_201_CREATED)
def create_location(
    body: LocationCreate,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    row = db.fetch_one(
        """
        INSERT INTO storage_location (
            name, parent_id, description, sort_order,
            address, phone, unit_number, gate_code, hours, website,
            latitude, longitude, place_id
        )
        VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
        RETURNING *
        """,
        (
            body.name.strip(),
            body.parent_id,
            body.description.strip(),
            body.sort_order,
            body.address.strip(),
            body.phone.strip(),
            body.unit_number.strip(),
            body.gate_code.strip(),
            body.hours.strip(),
            body.website.strip(),
            body.latitude,
            body.longitude,
            body.place_id.strip(),
        ),
    )
    assert row is not None
    paths = service.location_path_map(db)
    return _format_location(row, paths)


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

    out = _format_location(row, paths)
    out["boxes"] = [dict(b) for b in boxes]
    out["media"] = media_out
    return out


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
    new_lat = None if body.clear_coords else (body.latitude if body.latitude is not None else existing["latitude"])
    new_lon = None if body.clear_coords else (body.longitude if body.longitude is not None else existing["longitude"])
    updated = db.fetch_one(
        """
        UPDATE storage_location
        SET
            name = %s, parent_id = %s, description = %s, sort_order = %s,
            address = %s, phone = %s, unit_number = %s, gate_code = %s,
            hours = %s, website = %s, latitude = %s, longitude = %s,
            place_id = %s, updated_at = %s
        WHERE id = %s
        RETURNING *
        """,
        (
            body.name.strip() if body.name is not None else existing["name"],
            new_parent,
            body.description.strip() if body.description is not None else existing["description"],
            body.sort_order if body.sort_order is not None else existing["sort_order"],
            body.address.strip() if body.address is not None else existing["address"],
            body.phone.strip() if body.phone is not None else existing["phone"],
            body.unit_number.strip() if body.unit_number is not None else existing["unit_number"],
            body.gate_code.strip() if body.gate_code is not None else existing["gate_code"],
            body.hours.strip() if body.hours is not None else existing["hours"],
            body.website.strip() if body.website is not None else existing["website"],
            new_lat,
            new_lon,
            body.place_id.strip() if body.place_id is not None else existing["place_id"],
            datetime.now(UTC),
            location_id,
        ),
    )
    assert updated is not None
    paths = service.location_path_map(db)
    return _format_location(updated, paths)


@router.delete("/{location_id}")
def delete_location(
    location_id: int,
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    db.execute(
        "UPDATE media_asset SET scope = 'inbox', location_id = NULL WHERE location_id = %s AND scope = 'location'",
        (location_id,),
    )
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
