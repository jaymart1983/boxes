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
