"""Nearby storage facility lookup using OpenStreetMap Nominatim (free) or optional Google Places API."""

from __future__ import annotations

import logging
import math
from typing import Any

import httpx

log = logging.getLogger("moving.places")

NOMINATIM_URL = "https://nominatim.openstreetmap.org/search"
GOOGLE_PLACES_TEXT_URL = "https://places.googleapis.com/v1/places:searchText"
USER_AGENT = "MovingManager/0.1 (self-hosted household inventory)"


def haversine_miles(lat1: float, lon1: float, lat2: float, lon2: float) -> float:
    """Return great-circle distance in miles between two WGS84 points."""
    r = 3958.7613
    p1, p2 = math.radians(lat1), math.radians(lat2)
    dp = math.radians(lat2 - lat1)
    dl = math.radians(lon2 - lon1)
    a = math.sin(dp / 2) ** 2 + math.cos(p1) * math.cos(p2) * math.sin(dl / 2) ** 2
    return 2 * r * math.asin(min(1.0, math.sqrt(a)))


def _format_osm_address(row: dict[str, Any]) -> str:
    addr = row.get("address") or {}
    street = " ".join(p for p in [addr.get("house_number"), addr.get("road")] if p).strip()
    city = addr.get("city") or addr.get("town") or addr.get("village") or addr.get("hamlet") or ""
    state = addr.get("state") or ""
    postcode = addr.get("postcode") or ""
    state_zip = " ".join(p for p in [state, postcode] if p).strip()
    parts = [p for p in [street, city, state_zip] if p]
    if parts:
        return ", ".join(parts)
    return str(row.get("display_name") or "").strip()


async def _search_google_places(
    query: str,
    *,
    api_key: str,
    lat: float | None,
    lon: float | None,
    limit: int,
) -> list[dict[str, Any]]:
    body: dict[str, Any] = {"textQuery": query, "maxResultCount": limit}
    if lat is not None and lon is not None:
        body["locationBias"] = {
            "circle": {
                "center": {"latitude": lat, "longitude": lon},
                "radius": 40000.0,
            }
        }
    headers = {
        "X-Goog-Api-Key": api_key,
        "X-Goog-FieldMask": (
            "places.id,places.displayName,places.formattedAddress,"
            "places.nationalPhoneNumber,places.internationalPhoneNumber,"
            "places.websiteUri,places.location,places.regularOpeningHours.weekdayDescriptions"
        ),
    }
    async with httpx.AsyncClient(timeout=12.0) as client:
        resp = await client.post(GOOGLE_PLACES_TEXT_URL, json=body, headers=headers)
        resp.raise_for_status()
        data = resp.json()

    results: list[dict[str, Any]] = []
    for p in data.get("places") or []:
        loc = p.get("location") or {}
        plat = loc.get("latitude")
        plon = loc.get("longitude")
        if plat is None or plon is None:
            continue
        hours_list = (p.get("regularOpeningHours") or {}).get("weekdayDescriptions") or []
        dist = round(haversine_miles(lat, lon, float(plat), float(plon)), 2) if (lat is not None and lon is not None) else None
        results.append(
            {
                "place_id": str(p.get("id") or ""),
                "name": str((p.get("displayName") or {}).get("text") or query),
                "address": str(p.get("formattedAddress") or ""),
                "phone": str(p.get("nationalPhoneNumber") or p.get("internationalPhoneNumber") or ""),
                "website": str(p.get("websiteUri") or ""),
                "hours": "; ".join(hours_list[:3]) if hours_list else "",
                "latitude": float(plat),
                "longitude": float(plon),
                "distance_miles": dist,
                "source": "google_places",
            }
        )
    if lat is not None and lon is not None:
        results.sort(key=lambda x: x["distance_miles"] if x["distance_miles"] is not None else 1e9)
    return results[:limit]


async def _search_nominatim(
    query: str,
    *,
    lat: float | None,
    lon: float | None,
    limit: int,
) -> list[dict[str, Any]]:
    headers = {"User-Agent": USER_AGENT, "Accept-Language": "en-US,en;q=0.9"}

    async def _fetch(bounded: bool, delta_deg: float) -> list[dict[str, Any]]:
        params: dict[str, Any] = {
            "q": query,
            "format": "jsonv2",
            "addressdetails": 1,
            "extratags": 1,
            "namedetails": 1,
            "limit": max(limit, 10),
        }
        if lat is not None and lon is not None:
            params["viewbox"] = f"{lon - delta_deg},{lat + delta_deg},{lon + delta_deg},{lat - delta_deg}"
            params["bounded"] = 1 if bounded else 0
        async with httpx.AsyncClient(timeout=12.0, headers=headers) as client:
            resp = await client.get(NOMINATIM_URL, params=params)
            resp.raise_for_status()
            rows = resp.json()
            return rows if isinstance(rows, list) else []

    raw_rows: list[dict[str, Any]] = []
    if lat is not None and lon is not None:
        # Try local ~35 mile box first so closest branch always shows up
        raw_rows = await _fetch(bounded=True, delta_deg=0.55)
        if len(raw_rows) < 3:
            extra = await _fetch(bounded=False, delta_deg=0.55)
            seen_ids = {str(r.get("place_id")) for r in raw_rows}
            for r in extra:
                if str(r.get("place_id")) not in seen_ids:
                    raw_rows.append(r)
                    seen_ids.add(str(r.get("place_id")))
    else:
        raw_rows = await _fetch(bounded=False, delta_deg=0.55)

    results: list[dict[str, Any]] = []
    for r in raw_rows:
        try:
            plat = float(r["lat"])
            plon = float(r["lon"])
        except (KeyError, TypeError, ValueError):
            continue
        tags = r.get("extratags") or {}
        phone = str(tags.get("phone") or tags.get("contact:phone") or "").strip()
        website = str(tags.get("website") or tags.get("contact:website") or "").strip()
        hours = str(tags.get("opening_hours") or "").strip()
        name = str(r.get("name") or "").strip() or _format_osm_address(r).split(",", 1)[0]
        dist = round(haversine_miles(lat, lon, plat, plon), 2) if (lat is not None and lon is not None) else None
        results.append(
            {
                "place_id": f"osm:{r.get('osm_type', '')}:{r.get('osm_id', r.get('place_id', ''))}",
                "name": name,
                "address": _format_osm_address(r),
                "phone": phone,
                "website": website,
                "hours": hours,
                "latitude": plat,
                "longitude": plon,
                "distance_miles": dist,
                "source": "openstreetmap",
            }
        )

    if lat is not None and lon is not None:
        results.sort(key=lambda x: x["distance_miles"] if x["distance_miles"] is not None else 1e9)
    return results[:limit]


async def search_nearby_places(
    query: str,
    *,
    lat: float | None = None,
    lon: float | None = None,
    limit: int = 8,
    google_places_api_key: str = "",
) -> list[dict[str, Any]]:
    clean = query.strip()
    if not clean:
        return []
    if google_places_api_key:
        try:
            return await _search_google_places(
                clean, api_key=google_places_api_key, lat=lat, lon=lon, limit=limit
            )
        except Exception as exc:  # noqa: BLE001
            log.warning("Google Places lookup failed, falling back to OpenStreetMap: %s", exc)
    return await _search_nominatim(clean, lat=lat, lon=lon, limit=limit)
