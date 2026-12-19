"""OAuth 2.1 constants and AI client rules for /mcp (mirrors Scout's proven Gemini/Claude config)."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import timedelta
from urllib.parse import urlsplit

MCP_PATH = "/mcp"

ACCESS_TOKEN_LIFETIME = timedelta(hours=1)
REFRESH_TOKEN_LIFETIME = timedelta(days=90)
CODE_LIFETIME = timedelta(minutes=5)

SCOPE_READ = "moving:read"
SCOPE_WRITE = "moving:write"
ALL_SCOPES = (SCOPE_READ, SCOPE_WRITE)
IGNORED_SCOPES = frozenset({"offline_access", "openid", "profile", "email"})

ACCESS_PREFIX = "mm_at_"
REFRESH_PREFIX = "mm_rt_"
CODE_PREFIX = "mm_ac_"
CLIENT_SECRET_PREFIX = "mm_cs_"  # noqa: S105
PAT_PREFIX = "mm_pat_"  # noqa: S105

MAX_STATE_LENGTH = 4096

# Google Gemini custom connector redirect URIs
GOOGLE_REDIRECT_PREFIX = "https://oauth-redirect.googleusercontent.com/"
GOOGLE_REDIRECT_PATHS = ("/r/", "/a/")


@dataclass(frozen=True)
class CimdClient:
    client_id: str
    client_name: str
    redirect_uris: tuple[str, ...]


CLAUDE_CIMD = CimdClient(
    client_id="https://claude.ai/oauth/mcp-oauth-client-metadata",
    client_name="Claude",
    redirect_uris=("https://claude.ai/api/mcp/auth_callback",),
)

CIMD_ALLOWLIST: dict[str, CimdClient] = {CLAUDE_CIMD.client_id: CLAUDE_CIMD}
AI_APP_REDIRECT_URIS: tuple[str, ...] = (CLAUDE_CIMD.redirect_uris[0],)


def issuer(public_origin: str) -> str:
    return public_origin.rstrip("/")


def resource_url(public_origin: str) -> str:
    return issuer(public_origin) + MCP_PATH


def resource_metadata_url(public_origin: str) -> str:
    return issuer(public_origin) + "/.well-known/oauth-protected-resource" + MCP_PATH


def normalize_resource(value: str) -> str:
    v = value.strip()
    return v[:-1] if v.endswith("/") and v.count("/") > 3 else v


def is_google_redirect(uri: str) -> bool:
    if not uri.startswith(GOOGLE_REDIRECT_PREFIX):
        return False
    parsed = urlsplit(uri)
    return parsed.scheme == "https" and any(parsed.path.startswith(p) for p in GOOGLE_REDIRECT_PATHS)


def is_allowed_redirect_uri(
    uri: str,
    *,
    registered_uris: list[str],
    is_confidential: bool,
) -> bool:
    if uri in registered_uris:
        return True
    if not is_confidential:
        return False
    if is_google_redirect(uri) or uri in AI_APP_REDIRECT_URIS:
        return True
    parsed = urlsplit(uri)
    # Allow localhost callbacks for local CLI / Antigravity OAuth clients
    return parsed.scheme == "http" and parsed.hostname in {"127.0.0.1", "localhost"}


def parse_scopes(raw: str | None) -> list[str]:
    if not raw or not raw.strip():
        return list(ALL_SCOPES)
    out: list[str] = []
    for tok in raw.split():
        if tok in IGNORED_SCOPES:
            continue
        if tok in ALL_SCOPES and tok not in out:
            out.append(tok)
    return out or list(ALL_SCOPES)
