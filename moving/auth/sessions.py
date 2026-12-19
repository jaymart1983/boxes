"""Server-backed HttpOnly session management and cookie CSRF verification."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from urllib.parse import urlsplit

from fastapi import Request, Response

from moving.auth.crypto import keyed_hash, mint_token
from moving.config import Settings
from moving.db import Database

SESSION_HASH_CTX = "moving.session.v1"
SLIDING_REFRESH_AFTER = timedelta(hours=12)


@dataclass(frozen=True)
class UserSession:
    session_id: int
    user_id: int
    email: str
    display_name: str
    avatar_url: str
    role: str


def create_session(
    db: Database,
    settings: Settings,
    *,
    user_id: int,
    user_agent: str,
) -> tuple[str, datetime]:
    raw_token = mint_token("mm_sid_", 32)
    token_hash = keyed_hash(settings.session_key, raw_token, context=SESSION_HASH_CTX)
    expires_at = datetime.now(UTC) + timedelta(days=settings.session_days)
    db.execute(
        """
        INSERT INTO user_session (user_id, token_hash, user_agent, expires_at)
        VALUES (%s, %s, %s, %s)
        """,
        (user_id, token_hash, user_agent[:240], expires_at),
    )
    return raw_token, expires_at


def set_session_cookie(response: Response, settings: Settings, raw_token: str) -> None:
    max_age = settings.session_days * 86400
    response.set_cookie(
        key=settings.session_cookie_name,
        value=raw_token,
        max_age=max_age,
        httponly=True,
        secure=settings.is_https,
        samesite="lax",
        path="/",
    )


def clear_session_cookie(response: Response, settings: Settings) -> None:
    response.delete_cookie(
        key=settings.session_cookie_name,
        httponly=True,
        secure=settings.is_https,
        samesite="lax",
        path="/",
    )


def lookup_session(db: Database, settings: Settings, raw_token: str | None) -> UserSession | None:
    if not raw_token:
        return None
    token_hash = keyed_hash(settings.session_key, raw_token, context=SESSION_HASH_CTX)
    row = db.fetch_one(
        """
        SELECT
            s.id AS session_id,
            s.last_seen_at,
            s.expires_at,
            u.id AS user_id,
            u.email,
            u.display_name,
            u.avatar_url,
            u.role,
            u.is_active
        FROM user_session s
        JOIN app_user u ON u.id = s.user_id
        WHERE s.token_hash = %s
        """,
        (token_hash,),
    )
    if not row or not row["is_active"]:
        return None
    now = datetime.now(UTC)
    if row["expires_at"] <= now:
        db.execute("DELETE FROM user_session WHERE id = %s", (row["session_id"],))
        return None

    # Sliding expiration refresh every 12h
    if now - row["last_seen_at"] >= SLIDING_REFRESH_AFTER:
        new_expiry = now + timedelta(days=settings.session_days)
        db.execute(
            "UPDATE user_session SET last_seen_at = %s, expires_at = %s WHERE id = %s",
            (now, new_expiry, row["session_id"]),
        )

    return UserSession(
        session_id=int(row["session_id"]),
        user_id=int(row["user_id"]),
        email=str(row["email"]),
        display_name=str(row["display_name"]),
        avatar_url=str(row["avatar_url"]),
        role=str(row["role"]),
    )


def revoke_session_by_token(db: Database, settings: Settings, raw_token: str | None) -> None:
    if not raw_token:
        return
    token_hash = keyed_hash(settings.session_key, raw_token, context=SESSION_HASH_CTX)
    db.execute("DELETE FROM user_session WHERE token_hash = %s", (token_hash,))


def revoke_all_user_sessions(db: Database, user_id: int) -> None:
    db.execute("DELETE FROM user_session WHERE user_id = %s", (user_id,))


def verify_same_origin(request: Request, settings: Settings) -> bool:
    """Verify Origin (or Referer fallback) matches APP_PUBLIC_ORIGIN on mutating requests."""
    expected = settings.public_origin.rstrip("/")
    origin = (request.headers.get("origin") or "").strip().rstrip("/")
    if origin:
        return origin == expected
    referer = (request.headers.get("referer") or "").strip()
    if referer:
        parts = urlsplit(referer)
        ref_origin = f"{parts.scheme}://{parts.netloc}".rstrip("/")
        return ref_origin == expected
    # Browser fetches without Origin/Referer are rejected unless explicitly using Bearer auth.
    return False
