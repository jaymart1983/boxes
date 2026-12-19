"""Unified weighted FTS + trigram fuzzy search route."""

from __future__ import annotations

from typing import Any

from fastapi import APIRouter, Depends, Query

from moving.api import service
from moving.auth.deps import get_db, require_user
from moving.auth.sessions import UserSession
from moving.db import Database

router = APIRouter(prefix="/api/search", tags=["search"])


@router.get("")
def search_inventory(
    q: str = Query(min_length=1, max_length=200),
    scope: str = Query(default="all"),
    location_id: int | None = Query(default=None),
    status_filter: str | None = Query(default=None, alias="status"),
    limit: int = Query(default=25, ge=1, le=100),
    db: Database = Depends(get_db),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    if scope not in ("all", "boxes", "dispositions", "media"):
        scope = "all"
    return service.unified_search(
        db,
        q,
        scope=scope,
        location_id=location_id,
        status_filter=status_filter,
        limit=limit,
    )
