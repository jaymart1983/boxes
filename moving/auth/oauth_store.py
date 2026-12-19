"""Database persistence for OAuth 2.1 clients (manual + 1-click DCR), codes, tokens, and PATs."""

from __future__ import annotations

import secrets
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from typing import Any

from psycopg.types.json import Jsonb

from moving.auth import oauth_config as cfg
from moving.auth.crypto import constant_time_equals, keyed_hash, mint_token, verify_pkce_s256
from moving.config import Settings
from moving.db import Database

CLIENT_SECRET_CTX = "moving.oauth.client_secret.v1"  # noqa: S105
CODE_CTX = "moving.oauth.code.v1"
TOKEN_CTX = "moving.oauth.token.v1"  # noqa: S105
PAT_CTX = "moving.pat.v1"


@dataclass(frozen=True)
class McpCaller:
    auth_kind: str  # "oauth" | "pat"
    user_id: int
    email: str
    client_id: str
    scopes: frozenset[str]

    def has_scope(self, scope: str) -> bool:
        return scope in self.scopes


def purge_expired_pending_clients(db: Database) -> None:
    cutoff = datetime.now(UTC) - cfg.PENDING_CLIENT_TTL
    db.execute(
        "DELETE FROM oauth_client WHERE approved_at IS NULL AND revoked_at IS NULL AND created_at < %s",
        (cutoff,),
    )


def create_oauth_client(
    db: Database,
    settings: Settings,
    *,
    client_name: str,
    redirect_uris: list[str],
    user_id: int,
) -> dict[str, Any]:
    """Create a manually pre-approved confidential OAuth client (Advanced fallback)."""
    now = datetime.now(UTC)
    client_id = f"mm_cid_{secrets.token_hex(12)}"
    raw_secret = mint_token(cfg.CLIENT_SECRET_PREFIX, 32)
    secret_hash = keyed_hash(settings.session_key, raw_secret, context=CLIENT_SECRET_CTX)
    clean_uris = [u.strip() for u in redirect_uris if u.strip()]
    row = db.fetch_one(
        """
        INSERT INTO oauth_client (
            client_id, client_name, client_secret_hash, redirect_uris,
            is_confidential, created_by_user_id, approved_at,
            registration_source, token_endpoint_auth_method
        )
        VALUES (%s, %s, %s, %s, TRUE, %s, %s, 'manual', 'client_secret_post')
        RETURNING client_id, client_name, redirect_uris, created_at
        """,
        (client_id, client_name.strip(), secret_hash, Jsonb(clean_uris), user_id, now),
    )
    assert row is not None
    return {
        "client_id": row["client_id"],
        "client_name": row["client_name"],
        "client_secret": raw_secret,
        "redirect_uris": list(row["redirect_uris"] or []),
        "created_at": row["created_at"].isoformat(),
    }


def register_dynamic_client(
    db: Database,
    settings: Settings,
    *,
    client_name: str,
    redirect_uris: list[str],
    token_endpoint_auth_method: str,
) -> dict[str, Any]:
    """Register a temporary pending OAuth client (RFC 7591); activated only when user clicks Approve."""
    purge_expired_pending_clients(db)
    client_id = f"mm_dcr_{secrets.token_hex(12)}"
    is_confidential = token_endpoint_auth_method != "none"  # noqa: S105
    raw_secret: str | None = None
    secret_hash: str | None = None
    if is_confidential:
        raw_secret = mint_token(cfg.CLIENT_SECRET_PREFIX, 32)
        secret_hash = keyed_hash(settings.session_key, raw_secret, context=CLIENT_SECRET_CTX)

    now = datetime.now(UTC)
    db.execute(
        """
        INSERT INTO oauth_client (
            client_id, client_name, client_secret_hash, redirect_uris,
            is_confidential, approved_at, registration_source, token_endpoint_auth_method
        )
        VALUES (%s, %s, %s, %s, %s, NULL, 'dcr', %s)
        """,
        (
            client_id,
            client_name.strip()[: cfg.MAX_CLIENT_NAME_LENGTH] or "MCP Client",
            secret_hash,
            Jsonb(redirect_uris),
            is_confidential,
            token_endpoint_auth_method,
        ),
    )
    resp: dict[str, Any] = {
        "client_id": client_id,
        "client_name": client_name.strip()[: cfg.MAX_CLIENT_NAME_LENGTH] or "MCP Client",
        "redirect_uris": redirect_uris,
        "grant_types": ["authorization_code", "refresh_token"],
        "response_types": ["code"],
        "token_endpoint_auth_method": token_endpoint_auth_method,
        "client_id_issued_at": int(now.timestamp()),
    }
    if raw_secret is not None:
        resp["client_secret"] = raw_secret
        resp["client_secret_expires_at"] = 0
    return resp


def approve_oauth_client(
    db: Database,
    *,
    client_id: str,
    client_name: str,
    redirect_uri: str,
    user_id: int,
    is_confidential: bool,
    registration_source: str = "dcr",
) -> None:
    """Activate a pending DCR client (or record a CIMD client) upon explicit user consent."""
    now = datetime.now(UTC)
    row = db.fetch_one("SELECT client_id, redirect_uris FROM oauth_client WHERE client_id = %s", (client_id,))
    if row:
        uris = list(row["redirect_uris"] or [])
        if redirect_uri not in uris:
            uris.append(redirect_uri)
        db.execute(
            """
            UPDATE oauth_client
            SET approved_at = COALESCE(approved_at, %s),
                created_by_user_id = COALESCE(created_by_user_id, %s),
                redirect_uris = %s
            WHERE client_id = %s
            """,
            (now, user_id, Jsonb(uris), client_id),
        )
    else:
        # First-time approval of a CIMD public client (e.g. Claude) — record it so user can view/revoke it in Settings!
        db.execute(
            """
            INSERT INTO oauth_client (
                client_id, client_name, client_secret_hash, redirect_uris,
                is_confidential, created_by_user_id, approved_at,
                registration_source, token_endpoint_auth_method
            )
            VALUES (%s, %s, NULL, %s, %s, %s, %s, %s, 'none')
            ON CONFLICT (client_id) DO UPDATE
            SET revoked_at = NULL,
                approved_at = %s,
                redirect_uris = EXCLUDED.redirect_uris
            """,
            (client_id, client_name, Jsonb([redirect_uri]), is_confidential, user_id, now, registration_source, now),
        )


def list_oauth_clients(db: Database) -> list[dict[str, Any]]:
    """List only approved, non-revoked OAuth clients (hiding abandoned unapproved DCR attempts)."""
    purge_expired_pending_clients(db)
    rows = db.fetch_all(
        """
        SELECT
            c.client_id,
            c.client_name,
            c.redirect_uris,
            c.is_confidential,
            c.registration_source,
            c.approved_at,
            c.created_at,
            (
                SELECT count(*)
                FROM oauth_token t
                WHERE t.client_id = c.client_id
                  AND t.token_type = 'refresh'
                  AND t.revoked_at IS NULL
                  AND t.expires_at > now()
            ) AS active_grants
        FROM oauth_client c
        WHERE c.revoked_at IS NULL
          AND c.approved_at IS NOT NULL
        ORDER BY c.approved_at DESC, c.created_at DESC
        """
    )
    return [
        {
            "client_id": r["client_id"],
            "client_name": r["client_name"],
            "redirect_uris": list(r["redirect_uris"] or []),
            "is_confidential": bool(r["is_confidential"]),
            "registration_source": r["registration_source"],
            "active_grants": int(r["active_grants"]),
            "approved_at": r["approved_at"].isoformat() if r["approved_at"] else None,
            "created_at": r["created_at"].isoformat(),
        }
        for r in rows
    ]


def revoke_oauth_client(db: Database, client_id: str) -> bool:
    now = datetime.now(UTC)
    count = db.execute(
        "UPDATE oauth_client SET revoked_at = %s WHERE client_id = %s AND revoked_at IS NULL",
        (now, client_id),
    )
    token_count = db.execute(
        "UPDATE oauth_token SET revoked_at = %s WHERE client_id = %s AND revoked_at IS NULL",
        (now, client_id),
    )
    return count > 0 or token_count > 0


def lookup_oauth_client(db: Database, client_id: str, *, require_approved: bool = False) -> dict[str, Any] | None:
    if client_id in cfg.CIMD_ALLOWLIST:
        cimd = cfg.CIMD_ALLOWLIST[client_id]
        return {
            "client_id": cimd.client_id,
            "client_name": cimd.client_name,
            "client_secret_hash": None,
            "redirect_uris": list(cimd.redirect_uris),
            "is_confidential": False,
            "registration_source": "cimd",
            "approved_at": datetime.now(UTC),
        }
    row = db.fetch_one(
        "SELECT * FROM oauth_client WHERE client_id = %s AND revoked_at IS NULL",
        (client_id,),
    )
    if not row:
        return None
    if row["approved_at"] is None:
        if require_approved:
            return None
        if datetime.now(UTC) - row["created_at"] > cfg.PENDING_CLIENT_TTL:
            return None
    return {
        "client_id": row["client_id"],
        "client_name": row["client_name"],
        "client_secret_hash": row["client_secret_hash"],
        "redirect_uris": list(row["redirect_uris"] or []),
        "is_confidential": bool(row["is_confidential"]),
        "registration_source": row["registration_source"],
        "approved_at": row["approved_at"],
    }


def verify_client_secret(settings: Settings, client: dict[str, Any], raw_secret: str | None) -> bool:
    if not client["is_confidential"]:
        return True
    expected = client.get("client_secret_hash")
    if not expected or not raw_secret:
        return False
    actual = keyed_hash(settings.session_key, raw_secret, context=CLIENT_SECRET_CTX)
    return constant_time_equals(actual, expected)


def issue_authorization_code(
    db: Database,
    settings: Settings,
    *,
    client_id: str,
    user_id: int,
    redirect_uri: str,
    code_challenge: str,
    scopes: list[str],
    resource: str,
) -> str:
    raw_code = mint_token(cfg.CODE_PREFIX, 32)
    code_hash = keyed_hash(settings.session_key, raw_code, context=CODE_CTX)
    expires_at = datetime.now(UTC) + cfg.CODE_LIFETIME
    db.execute(
        """
        INSERT INTO oauth_code (code_hash, client_id, user_id, redirect_uri, code_challenge, code_challenge_method, scopes, resource, expires_at)
        VALUES (%s, %s, %s, %s, %s, 'S256', %s, %s, %s)
        """,
        (code_hash, client_id, user_id, redirect_uri, code_challenge, " ".join(scopes), resource, expires_at),
    )
    return raw_code


def _mint_token_pair(
    db: Database,
    settings: Settings,
    *,
    client_id: str,
    user_id: int,
    scopes: str,
    resource: str,
    family_id: str | None = None,
) -> dict[str, Any]:
    now = datetime.now(UTC)
    fam = family_id or secrets.token_hex(16)
    access_raw = mint_token(cfg.ACCESS_PREFIX, 32)
    refresh_raw = mint_token(cfg.REFRESH_PREFIX, 32)
    db.execute(
        """
        INSERT INTO oauth_token (token_hash, token_type, client_id, user_id, scopes, resource, family_id, expires_at)
        VALUES (%s, 'access', %s, %s, %s, %s, %s, %s),
               (%s, 'refresh', %s, %s, %s, %s, %s, %s)
        """,
        (
            keyed_hash(settings.session_key, access_raw, context=TOKEN_CTX),
            client_id,
            user_id,
            scopes,
            resource,
            fam,
            now + cfg.ACCESS_TOKEN_LIFETIME,
            keyed_hash(settings.session_key, refresh_raw, context=TOKEN_CTX),
            client_id,
            user_id,
            scopes,
            resource,
            fam,
            now + cfg.REFRESH_TOKEN_LIFETIME,
        ),
    )
    return {
        "access_token": access_raw,
        "token_type": "Bearer",
        "expires_in": int(cfg.ACCESS_TOKEN_LIFETIME.total_seconds()),
        "refresh_token": refresh_raw,
        "scope": scopes,
    }


def exchange_authorization_code(
    db: Database,
    settings: Settings,
    *,
    code: str,
    client_id: str,
    redirect_uri: str,
    code_verifier: str,
) -> dict[str, Any] | None:
    now = datetime.now(UTC)
    code_hash = keyed_hash(settings.session_key, code, context=CODE_CTX)
    row = db.fetch_one(
        """
        UPDATE oauth_code
        SET consumed_at = %s
        WHERE code_hash = %s
          AND consumed_at IS NULL
          AND expires_at > %s
        RETURNING *
        """,
        (now, code_hash, now),
    )
    if not row:
        return None
    if row["client_id"] != client_id or row["redirect_uri"] != redirect_uri:
        return None
    if not verify_pkce_s256(code_verifier, str(row["code_challenge"])):
        return None
    return _mint_token_pair(
        db,
        settings,
        client_id=client_id,
        user_id=int(row["user_id"]),
        scopes=str(row["scopes"]),
        resource=str(row["resource"]),
    )


def rotate_refresh_token(
    db: Database,
    settings: Settings,
    *,
    refresh_token: str,
    client_id: str,
) -> dict[str, Any] | None:
    now = datetime.now(UTC)
    token_hash = keyed_hash(settings.session_key, refresh_token, context=TOKEN_CTX)
    row = db.fetch_one(
        """
        UPDATE oauth_token
        SET revoked_at = %s
        WHERE token_hash = %s
          AND token_type = 'refresh'
          AND client_id = %s
          AND revoked_at IS NULL
          AND expires_at > %s
        RETURNING *
        """,
        (now, token_hash, client_id, now),
    )
    if not row:
        return None
    return _mint_token_pair(
        db,
        settings,
        client_id=client_id,
        user_id=int(row["user_id"]),
        scopes=str(row["scopes"]),
        resource=str(row["resource"]),
        family_id=str(row["family_id"]),
    )


def create_personal_access_token(
    db: Database,
    settings: Settings,
    *,
    user_id: int,
    name: str,
    scopes: list[str],
    expires_days: int | None = None,
) -> dict[str, Any]:
    raw_token = mint_token(cfg.PAT_PREFIX, 32)
    token_hash = keyed_hash(settings.session_key, raw_token, context=PAT_CTX)
    expires_at = (datetime.now(UTC) + timedelta(days=expires_days)) if expires_days else None
    clean_scopes = " ".join(s for s in scopes if s in cfg.ALL_SCOPES) or " ".join(cfg.ALL_SCOPES)
    row = db.fetch_one(
        """
        INSERT INTO personal_access_token (user_id, name, token_prefix, token_hash, scopes, expires_at)
        VALUES (%s, %s, %s, %s, %s, %s)
        RETURNING id, name, token_prefix, scopes, expires_at, created_at
        """,
        (user_id, name.strip(), raw_token[:14], token_hash, clean_scopes, expires_at),
    )
    assert row is not None
    return {
        "id": int(row["id"]),
        "name": row["name"],
        "token": raw_token,
        "token_prefix": row["token_prefix"],
        "scopes": row["scopes"].split(),
        "expires_at": row["expires_at"].isoformat() if row["expires_at"] else None,
        "created_at": row["created_at"].isoformat(),
    }


def list_personal_access_tokens(db: Database, user_id: int) -> list[dict[str, Any]]:
    rows = db.fetch_all(
        """
        SELECT id, name, token_prefix, scopes, expires_at, last_used_at, created_at
        FROM personal_access_token
        WHERE user_id = %s AND revoked_at IS NULL
        ORDER BY created_at DESC
        """,
        (user_id,),
    )
    return [
        {
            "id": int(r["id"]),
            "name": r["name"],
            "token_prefix": r["token_prefix"],
            "scopes": str(r["scopes"]).split(),
            "expires_at": r["expires_at"].isoformat() if r["expires_at"] else None,
            "last_used_at": r["last_used_at"].isoformat() if r["last_used_at"] else None,
            "created_at": r["created_at"].isoformat(),
        }
        for r in rows
    ]


def revoke_personal_access_token(db: Database, *, user_id: int, token_id: int) -> bool:
    count = db.execute(
        "UPDATE personal_access_token SET revoked_at = %s WHERE id = %s AND user_id = %s AND revoked_at IS NULL",
        (datetime.now(UTC), token_id, user_id),
    )
    return count > 0


def verify_bearer_token(db: Database, settings: Settings, raw_token: str) -> McpCaller | None:
    """Validate either an OAuth 2.1 access token (mm_at_) or a Personal Access Token (mm_pat_)."""
    now = datetime.now(UTC)
    if raw_token.startswith(cfg.PAT_PREFIX):
        th = keyed_hash(settings.session_key, raw_token, context=PAT_CTX)
        row = db.fetch_one(
            """
            SELECT p.id, p.user_id, p.name, p.scopes, p.expires_at, u.email, u.is_active
            FROM personal_access_token p
            JOIN app_user u ON u.id = p.user_id
            WHERE p.token_hash = %s AND p.revoked_at IS NULL
            """,
            (th,),
        )
        if not row or not row["is_active"]:
            return None
        if row["expires_at"] is not None and row["expires_at"] <= now:
            return None
        db.execute("UPDATE personal_access_token SET last_used_at = %s WHERE id = %s", (now, row["id"]))
        return McpCaller(
            auth_kind="pat",
            user_id=int(row["user_id"]),
            email=str(row["email"]),
            client_id=f"pat:{row['id']}:{row['name']}",
            scopes=frozenset(str(row["scopes"]).split()),
        )

    if raw_token.startswith(cfg.ACCESS_PREFIX):
        th = keyed_hash(settings.session_key, raw_token, context=TOKEN_CTX)
        expected_resource = cfg.normalize_resource(cfg.resource_url(settings.public_origin))
        row = db.fetch_one(
            """
            SELECT t.user_id, t.client_id, t.scopes, t.resource, t.expires_at, u.email, u.is_active
            FROM oauth_token t
            JOIN app_user u ON u.id = t.user_id
            WHERE t.token_hash = %s
              AND t.token_type = 'access'
              AND t.revoked_at IS NULL
            """,
            (th,),
        )
        if not row or not row["is_active"] or row["expires_at"] <= now:
            return None
        if cfg.normalize_resource(str(row["resource"])) != expected_resource:
            return None
        return McpCaller(
            auth_kind="oauth",
            user_id=int(row["user_id"]),
            email=str(row["email"]),
            client_id=str(row["client_id"]),
            scopes=frozenset(str(row["scopes"]).split()),
        )

    return None
