"""Cryptographic helpers for token hashing, PKCE, and safe redirect checks."""

from __future__ import annotations

import base64
import hashlib
import hmac
import secrets
from urllib.parse import urlsplit

SHORT_CODE_ALPHABET = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"


def keyed_hash(secret_key: str, value: str, *, context: str) -> str:
    """Compute hex HMAC-SHA256 with domain separation."""
    mac = hmac.new(secret_key.encode("utf-8"), digestmod=hashlib.sha256)
    mac.update(context.encode("utf-8"))
    mac.update(b"\x00")
    mac.update(value.encode("utf-8"))
    return mac.hexdigest()


def constant_time_equals(a: str, b: str) -> bool:
    return hmac.compare_digest(a.encode("utf-8"), b.encode("utf-8"))


def mint_token(prefix: str = "", nbytes: int = 32) -> str:
    return f"{prefix}{secrets.token_urlsafe(nbytes)}"


def mint_short_code(length: int = 6) -> str:
    return "".join(secrets.choice(SHORT_CODE_ALPHABET) for _ in range(length))


def pkce_s256(code_verifier: str) -> str:
    digest = hashlib.sha256(code_verifier.encode("ascii")).digest()
    return base64.urlsafe_b64encode(digest).rstrip(b"=").decode("ascii")


def verify_pkce_s256(code_verifier: str, expected_challenge: str) -> bool:
    if not (43 <= len(code_verifier) <= 128):
        return False
    return constant_time_equals(pkce_s256(code_verifier), expected_challenge)


def sanitize_next_path(raw: str | None) -> str:
    """Allow only same-origin relative paths (preserving query string)."""
    if not raw:
        return "/"
    candidate = raw.strip()
    if not candidate.startswith("/") or candidate.startswith("//") or "\\" in candidate:
        return "/"
    parsed = urlsplit(candidate)
    if parsed.scheme or parsed.netloc:
        return "/"
    return candidate
