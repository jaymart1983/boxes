"""Tests for locations, boxes, pre-printed tag batching, dispositions, and fuzzy FTS search."""

from __future__ import annotations

from fastapi.testclient import TestClient


def test_locations_boxes_items_dispositions_and_fuzzy_search(authed_client: TestClient) -> None:
    # 1. Create hierarchical locations
    unit = authed_client.post("/api/locations", json={"name": "Storage Unit 12"}).json()
    wall = authed_client.post(
        "/api/locations",
        json={"name": "Back Left Wall", "parent_id": unit["id"]},
    ).json()
    assert wall["path"] == "Storage Unit 12 › Back Left Wall"

    # 2. Create box #42 and add items
    box = authed_client.post(
        "/api/boxes",
        json={
            "box_number": 42,
            "title": "Dining Linens",
            "category_room": "Dining",
            "location_id": wall["id"],
            "position_hint": "Second stack from left",
            "is_fragile": True,
        },
    )
    assert box.status_code == 201
    box_data = box.json()
    assert box_data["box_number"] == 42
    assert box_data["location_path"] == "Storage Unit 12 › Back Left Wall"

    added = authed_client.post(
        "/api/boxes/42/items",
        json={"name": "Green tablecloth", "color_details": "Forest green linen", "quantity": 1},
    )
    assert added.status_code == 201

    # 3. Record a donated item
    donated = authed_client.post(
        "/api/dispositions",
        json={
            "name": "Chrome 4-slice toaster",
            "disposition": "donated",
            "recipient_or_buyer": "Goodwill",
            "notes": "Dropped off Saturday morning",
        },
    )
    assert donated.status_code == 201

    # 4. Fuzzy search: "table cloth" (with space) must still match "Green tablecloth" via pg_trgm/compact match!
    s1 = authed_client.get("/api/search?q=table+cloth").json()
    assert len(s1["boxes"]) == 1
    assert s1["boxes"][0]["box_number"] == 42

    # 5. Box number direct hit
    s2 = authed_client.get("/api/search?q=42").json()
    assert s2["boxes"][0]["box_number"] == 42

    # 6. Donated item hit
    s3 = authed_client.get("/api/search?q=toaster").json()
    assert len(s3["dispositions"]) == 1
    assert s3["dispositions"][0]["disposition"] == "donated"

    # 7. Pre-printed tag batch + claiming unassigned tag
    batch = authed_client.post("/api/boxes/tags/batch", json={"count": 3, "assign_numbers": False}).json()
    assert len(batch["tags"]) == 3
    code = batch["tags"][0]["short_code"]
    assert batch["tags"][0]["box_number"] is None

    claimed = authed_client.patch(
        f"/api/boxes/{code}",
        json={"box_number": 99, "title": "Tools", "category_room": "Garage"},
    )
    assert claimed.status_code == 200
    assert claimed.json()["box_number"] == 99
    assert claimed.json()["status"] == "packing"


def test_storage_facility_metadata_and_place_search(authed_client: TestClient, monkeypatch) -> None:
    # Verify security headers permit same-origin geolocation & OSM tiles
    hz = authed_client.get("/healthz")
    assert "geolocation=(self)" in hz.headers["permissions-policy"]
    assert "tile.openstreetmap.org" in hz.headers["content-security-policy"]

    # Create facility with full contact/location metadata
    created = authed_client.post(
        "/api/locations",
        json={
            "name": "Public Storage",
            "address": "12249 116th Ave NE, Kirkland, WA 98034",
            "phone": "+1 425-555-0199",
            "unit_number": "Unit 214",
            "gate_code": "#4829*",
            "hours": "Daily 6am-9pm",
            "website": "https://example.com/storage",
            "latitude": 47.70817,
            "longitude": -122.17669,
            "place_id": "osm:node:12345",
        },
    )
    assert created.status_code == 201
    loc = created.json()
    assert loc["phone"] == "+1 425-555-0199"
    assert loc["unit_number"] == "Unit 214"
    assert loc["gate_code"] == "#4829*"
    assert loc["latitude"] == 47.70817

    detail = authed_client.get(f"/api/locations/{loc['id']}").json()
    assert detail["address"] == "12249 116th Ave NE, Kirkland, WA 98034"
    assert detail["hours"] == "Daily 6am-9pm"

    # Mock place lookup and confirm endpoint returns sorted nearby results
    async def fake_search(q: str, *, lat=None, lon=None, limit=8, google_places_api_key=""):
        assert q == "Public Storage"
        assert lat == 47.70 and lon == -122.18
        return [
            {
                "place_id": "osm:way:1",
                "name": "Public Storage",
                "address": "12249 116th Ave NE, Kirkland, WA 98034",
                "phone": "+1 425-555-0199",
                "website": "https://example.com/storage",
                "hours": "Mo-Su 06:00-21:00",
                "latitude": 47.70817,
                "longitude": -122.17669,
                "distance_miles": 0.59,
                "source": "openstreetmap",
            }
        ]

    from moving.api import places

    monkeypatch.setattr(places, "search_nearby_places", fake_search)
    res = authed_client.get("/api/locations/place-search?q=Public+Storage&lat=47.70&lon=-122.18")
    assert res.status_code == 200
    body = res.json()
    assert len(body["results"]) == 1
    assert body["results"][0]["distance_miles"] == 0.59
    assert body["results"][0]["phone"] == "+1 425-555-0199"

    # Delete facility cleanly
    assert authed_client.delete(f"/api/locations/{loc['id']}").status_code == 200
    assert authed_client.get(f"/api/locations/{loc['id']}").status_code == 404

