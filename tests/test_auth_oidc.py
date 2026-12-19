"""Tests for Google OIDC login, email allowlist, immutable sub pinning, sessions, and CSRF."""

from __future__ import annotations

from urllib.parse import parse_qs, urlsplit

import pytest
from fastapi.testclient import TestClient

from moving.config import load_settings
from tests.conftest import FakeGoogleOidcClient


def test_config_fails_closed_in_production() -> None:
    base = {
        "DATABASE_URL": "postgres://u:p@db:5432/moving",
        "APP_PUBLIC_ORIGIN": "https://boxes.example.com",
        "APP_SESSION_KEY": "a-very-long-random-session-key-value",
    }
    with pytest.raises(RuntimeError, match="GOOGLE_CLIENT_ID"):
        load_settings(base)

    with pytest.raises(RuntimeError, match="AUTH_ALLOWED_EMAILS"):
        load_settings({**base, "GOOGLE_CLIENT_ID": "cid", "GOOGLE_CLIENT_SECRET": "sec"})

    with pytest.raises(RuntimeError, match="AUTH_DEV_LOGIN"):
        load_settings({**base, "AUTH_DEV_LOGIN": "1"})


def test_google_oidc_allowlisted_login_and_sub_pinning(
    client: TestClient,
    oidc_fake: FakeGoogleOidcClient,
) -> None:
    # Start OIDC flow preserving deep link /b/42
    start = client.get("/auth/google/start?next=/b/42", follow_redirects=False)
    assert start.status_code == 302
    loc = urlsplit(start.headers["location"])
    assert loc.netloc == "accounts.google.com"
    qs = parse_qs(loc.query)
    state = qs["state"][0]
    assert qs["code_challenge_method"] == ["S256"]

    oidc_fake.next_claims = {
        "sub": "google-sub-1001",
        "email": "Alice@Example.com",
        "name": "Alice Smith",
        "picture": "https://lh3.googleusercontent.com/a/alice",
        "email_verified": True,
    }
    cb = client.get(f"/auth/google/callback?code=auth-code-1&state={state}", follow_redirects=False)
    assert cb.status_code == 303
    assert cb.headers["location"] == "/b/42"

    me = client.get("/api/auth/me")
    assert me.status_code == 200
    data = me.json()
    assert data["authenticated"] is True
    assert data["user"]["email"] == "alice@example.com"
    assert data["user"]["role"] == "admin"

    # Replaying the same state must fail (single-use transaction)
    replay = client.get(f"/auth/google/callback?code=auth-code-1&state={state}", follow_redirects=False)
    assert replay.status_code == 400


def test_google_oidc_denies_non_allowlisted_email(
    client: TestClient,
    oidc_fake: FakeGoogleOidcClient,
) -> None:
    start = client.get("/auth/google/start", follow_redirects=False)
    state = parse_qs(urlsplit(start.headers["location"]).query)["state"][0]

    oidc_fake.next_claims = {
        "sub": "google-sub-stranger",
        "email": "stranger@example.com",
        "name": "Stranger",
        "email_verified": True,
    }
    cb = client.get(f"/auth/google/callback?code=c2&state={state}", follow_redirects=False)
    assert cb.status_code == 403

    me = client.get("/api/auth/me")
    assert me.json()["authenticated"] is False


def test_csrf_and_logout_all(authed_client: TestClient) -> None:
    # Cross-origin POST is rejected
    bad = authed_client.post(
        "/api/boxes",
        json={"title": "Should fail"},
        headers={"Origin": "https://evil.example.net"},
    )
    assert bad.status_code == 403

    # Same-origin succeeds
    ok = authed_client.post("/api/boxes", json={"title": "Kitchen"})
    assert ok.status_code == 201

    # Logout all clears session
    out = authed_client.post("/api/auth/logout-all")
    assert out.status_code == 200
    assert authed_client.get("/api/auth/me").json()["authenticated"] is False
