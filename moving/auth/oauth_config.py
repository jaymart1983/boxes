"""OAuth 2.1 constants and 1-click Dynamic Client Registration (RFC 7591) rules for /mcp."""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import timedelta
from urllib.parse import urlsplit

MCP_PATH = "/mcp"

ACCESS_TOKEN_LIFETIME = timedelta(hours=1)
REFRESH_TOKEN_LIFETIME = timedelta(days=90)
CODE_LIFETIME = timedelta(minutes=5)
PENDING_CLIENT_TTL = timedelta(minutes=30)

SCOPE_READ = "moving:read"
SCOPE_WRITE = "moving:write"
ALL_SCOPES = (SCOPE_READ, SCOPE_WRITE)
IGNORED_SCOPES = frozenset({"offline_access", "openid", "profile", "email", "mcp:tools"})

ACCESS_PREFIX = "mm_at_"
REFRESH_PREFIX = "mm_rt_"
CODE_PREFIX = "mm_ac_"
CLIENT_SECRET_PREFIX = "mm_cs_"  # noqa: S105
PAT_PREFIX = "mm_pat_"  # noqa: S105

MAX_STATE_LENGTH = 4096
MAX_CLIENT_NAME_LENGTH = 100
MAX_REDIRECT_URIS = 8
MAX_REDIRECT_URI_LENGTH = 500
VALID_AUTH_METHODS = frozenset({"none", "client_secret_post", "client_secret_basic"})

# Google Gemini custom connector redirect URIs
GOOGLE_REDIRECT_PREFIX = "https://oauth-redirect.googleusercontent.com/"
GOOGLE_REDIRECT_PATHS = ("/r/", "/a/")

# Safe URI schemes allowed for native desktop/mobile MCP client callbacks (excluding dangerous web schemes)
_SCHEME_RE = re.compile(r"^[a-z][a-z0-9+.-]{1,31}$")
_FORBIDDEN_SCHEMES = frozenset({"javascript", "data", "vbscript", "file", "blob", "about"})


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


def is_valid_registration_redirect_uri(uri: str) -> bool:
    """Validate a redirect URI submitted during RFC 7591 Dynamic Client Registration."""
    if not uri or len(uri) > MAX_REDIRECT_URI_LENGTH or any(c.isspace() for c in uri):
        return False
    parsed = urlsplit(uri)
    scheme = parsed.scheme.lower()
    if not scheme or scheme in _FORBIDDEN_SCHEMES or not _SCHEME_RE.fullmatch(scheme):
        return False
    if parsed.fragment:
        return False
    if scheme == "https":
        return bool(parsed.hostname)
    if scheme == "http":
        return parsed.hostname in {"127.0.0.1", "localhost", "::1"}
    # Native app custom URI scheme (e.g. cursor://, vscode://, antigravity://)
    return bool(parsed.netloc or parsed.path)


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
