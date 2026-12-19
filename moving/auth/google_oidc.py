"""Google OpenID Connect (OIDC) authorization code + PKCE + JWKS verification."""

from __future__ import annotations

import logging
import secrets
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from typing import Any
from urllib.parse import urlencode

import httpx
import jwt
from jwt import PyJWKClient

from moving.auth.crypto import constant_time_equals, keyed_hash, pkce_s256, sanitize_next_path
from moving.config import Settings
from moving.db import Database

log = logging.getLogger("moving.auth.google")

GOOGLE_AUTH_URL = "https://accounts.google.com/o/oauth2/v2/auth"
GOOGLE_TOKEN_URL = "https://oauth2.googleapis.com/token"  # noqa: S105
GOOGLE_JWKS_URL = "https://www.googleapis.com/oauth2/v3/certs"
GOOGLE_ISSUERS = ("https://accounts.google.com", "accounts.google.com")

OIDC_STATE_CTX = "moving.oidc.state.v1"
OIDC_NONCE_CTX = "moving.oidc.nonce.v1"
OIDC_TX_TTL = timedelta(minutes=10)


@dataclass(frozen=True)
class GoogleIdentity:
    sub: str
    email: str
    display_name: str
    avatar_url: str


class OidcError(Exception):
    """Raised when Google OIDC authentication fails."""

    def __init__(self, message: str, *, status_code: int = 400) -> None:
        super().__init__(message)
        self.status_code = status_code


class GoogleOidcClient:
    """Handles Google OIDC redirect construction, code exchange, and ID-token verification."""

    def __init__(self, settings: Settings) -> None:
        self._settings = settings
        self._jwk_client = PyJWKClient(GOOGLE_JWKS_URL, cache_keys=True, lifespan=3600)

    def start_authorization(self, db: Database, *, next_path: str | None) -> str:
        if not self._settings.google_client_id or not self._settings.google_client_secret:
            raise OidcError("Google sign-in is not configured on this server.", status_code=503)

        safe_next = sanitize_next_path(next_path)
        state = secrets.token_urlsafe(32)
        nonce = secrets.token_urlsafe(32)
        code_verifier = secrets.token_urlsafe(48)
        code_challenge = pkce_s256(code_verifier)

        now = datetime.now(UTC)
        db.execute("DELETE FROM oidc_tx WHERE expires_at <= %s", (now,))
        db.execute(
            """
            INSERT INTO oidc_tx (state_hash, nonce_hash, code_verifier, next_path, expires_at)
            VALUES (%s, %s, %s, %s, %s)
            """,
            (
                keyed_hash(self._settings.session_key, state, context=OIDC_STATE_CTX),
                keyed_hash(self._settings.session_key, nonce, context=OIDC_NONCE_CTX),
                code_verifier,
                safe_next,
                now + OIDC_TX_TTL,
            ),
        )

        params = urlencode(
            {
                "client_id": self._settings.google_client_id,
                "redirect_uri": self._settings.google_redirect_uri,
                "response_type": "code",
                "scope": "openid email profile",
                "state": state,
                "nonce": nonce,
                "code_challenge": code_challenge,
                "code_challenge_method": "S256",
                "prompt": "select_account",
            }
        )
        return f"{GOOGLE_AUTH_URL}?{params}"

    async def exchange_code(self, code: str, code_verifier: str) -> dict[str, Any]:
        payload = {
            "client_id": self._settings.google_client_id,
            "client_secret": self._settings.google_client_secret,
            "code": code,
            "code_verifier": code_verifier,
            "grant_type": "authorization_code",
            "redirect_uri": self._settings.google_redirect_uri,
        }
        async with httpx.AsyncClient(timeout=15.0) as client:
            resp = await client.post(GOOGLE_TOKEN_URL, data=payload)
        if resp.status_code != 200:
            log.warning("Google token exchange failed with status %s", resp.status_code)
            raise OidcError("Google token exchange failed.", status_code=400)
        return resp.json()

    def verify_id_token(self, id_token: str) -> dict[str, Any]:
        try:
            signing_key = self._jwk_client.get_signing_key_from_jwt(id_token)
            claims = jwt.decode(
                id_token,
                signing_key.key,
                algorithms=["RS256", "ES256"],
                audience=self._settings.google_client_id,
                leeway=60,
                options={"require": ["exp", "iss", "aud", "sub", "email"]},
            )
        except Exception as exc:  # noqa: BLE001
            log.warning("Google ID token validation error: %s", exc)
            raise OidcError("Invalid Google ID token.", status_code=401) from exc

        if claims.get("iss") not in GOOGLE_ISSUERS:
            raise OidcError("Unexpected ID token issuer.", status_code=401)
        return claims

    async def complete_callback(
        self,
        db: Database,
        *,
        code: str,
        state: str,
    ) -> tuple[GoogleIdentity, str]:
        state_hash = keyed_hash(self._settings.session_key, state, context=OIDC_STATE_CTX)
        tx = db.fetch_one(
            """
            DELETE FROM oidc_tx
            WHERE state_hash = %s
            RETURNING nonce_hash, code_verifier, next_path, expires_at
            """,
            (state_hash,),
        )
        if not tx:
            raise OidcError("Sign-in session expired or already used. Please try again.", status_code=400)
        if tx["expires_at"] <= datetime.now(UTC):
            raise OidcError("Sign-in session expired. Please try again.", status_code=400)

        token_data = await self.exchange_code(code, str(tx["code_verifier"]))
        raw_id_token = token_data.get("id_token")
        if not isinstance(raw_id_token, str) or not raw_id_token:
            raise OidcError("Google did not return an ID token.", status_code=400)

        claims = self.verify_id_token(raw_id_token)
        raw_nonce = str(claims.get("nonce") or "")
        expected_nonce_hash = str(tx["nonce_hash"])
        actual_nonce_hash = keyed_hash(self._settings.session_key, raw_nonce, context=OIDC_NONCE_CTX)
        if not raw_nonce or not constant_time_equals(actual_nonce_hash, expected_nonce_hash):
            raise OidcError("OIDC nonce mismatch.", status_code=401)

        if claims.get("email_verified") is not True:
            raise OidcError("Google account email is not verified.", status_code=403)

        sub = str(claims.get("sub") or "").strip()
        email = str(claims.get("email") or "").strip().lower()
        if not sub or not email:
            raise OidcError("Missing identity claims from Google.", status_code=401)

        identity = GoogleIdentity(
            sub=sub,
            email=email,
            display_name=str(claims.get("name") or email.split("@", 1)[0]).strip(),
            avatar_url=str(claims.get("picture") or "").strip(),
        )
        return identity, sanitize_next_path(str(tx["next_path"]))


def resolve_or_provision_user(
    db: Database,
    settings: Settings,
    identity: GoogleIdentity,
) -> dict[str, Any]:
    """Bind immutable Google sub on first allowlisted login; deny non-allowlisted emails."""
    now = datetime.now(UTC)

    # 1. Lookup by immutable Google sub
    user = db.fetch_one("SELECT * FROM app_user WHERE google_sub = %s", (identity.sub,))
    if user:
        if not user["is_active"]:
            db.audit("user", str(user["id"]), "auth.google.inactive", {"email": identity.email})
            raise OidcError("This account is disabled.", status_code=403)
        if settings.allowed_emails and identity.email not in settings.allowed_emails:
            db.audit("user", str(user["id"]), "auth.google.denied", {"email": identity.email})
            raise OidcError("Your Google account is not on the allowlist for this server.", status_code=403)
        role = "admin" if identity.email in settings.admin_emails else user["role"]
        updated = db.fetch_one(
            """
            UPDATE app_user
            SET email = %s, display_name = %s, avatar_url = %s, role = %s, last_login_at = %s
            WHERE id = %s
            RETURNING *
            """,
            (identity.email, identity.display_name, identity.avatar_url, role, now, user["id"]),
        )
        assert updated is not None
        return updated

    # 2. Not yet pinned by sub — check allowlist
    if identity.email not in settings.allowed_emails:
        db.audit("system", identity.email, "auth.google.denied", {"sub": identity.sub})
        raise OidcError("Your Google account is not authorized for this server.", status_code=403)

    role = "admin" if (identity.email in settings.admin_emails or not settings.admin_emails) else "member"
    existing_email = db.fetch_one("SELECT * FROM app_user WHERE email = %s", (identity.email,))
    if existing_email:
        updated = db.fetch_one(
            """
            UPDATE app_user
            SET google_sub = %s, display_name = %s, avatar_url = %s, role = %s, last_login_at = %s
            WHERE id = %s
            RETURNING *
            """,
            (identity.sub, identity.display_name, identity.avatar_url, role, now, existing_email["id"]),
        )
        assert updated is not None
        return updated

    created = db.fetch_one(
        """
        INSERT INTO app_user (google_sub, email, display_name, avatar_url, role, last_login_at)
        VALUES (%s, %s, %s, %s, %s, %s)
        RETURNING *
        """,
        (identity.sub, identity.email, identity.display_name, identity.avatar_url, role, now),
    )
    assert created is not None
    db.audit("user", str(created["id"]), "auth.google.provisioned", {"email": identity.email, "role": role})
    return created
