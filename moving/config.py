"""Application settings loaded from environment variables.

Fails closed on missing security settings outside localhost dev/test mode.
"""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path
from urllib.parse import urlsplit


def _parse_email_set(raw: str) -> frozenset[str]:
    return frozenset(item.strip().lower() for item in raw.split(",") if item.strip())


def is_local_origin(origin: str) -> bool:
    parsed = urlsplit(origin)
    return parsed.scheme == "http" and parsed.hostname in {"127.0.0.1", "localhost"}


@dataclass(frozen=True)
class Settings:
    database_url: str
    public_origin: str
    session_key: str
    google_client_id: str
    google_client_secret: str
    allowed_emails: frozenset[str]
    admin_emails: frozenset[str]
    session_days: int
    media_dir: Path
    web_dir: Path
    app_name: str
    app_short_name: str
    dev_login_enabled: bool
    max_upload_bytes: int
    google_places_api_key: str = ""
    gemini_api_key: str = ""
    gemini_model: str = "gemini-3.5-flash-lite"
    ai_auto_analyze: bool = True

    @property
    def ai_enabled(self) -> bool:
        return bool(self.gemini_api_key)

    @property
    def is_https(self) -> bool:
        return urlsplit(self.public_origin).scheme == "https"

    @property
    def session_cookie_name(self) -> str:
        return "__Host-moving_session" if self.is_https else "moving_session"

    @property
    def google_redirect_uri(self) -> str:
        return f"{self.public_origin}/auth/google/callback"


def load_settings(env: dict[str, str] | None = None) -> Settings:
    src = env if env is not None else os.environ

    database_url = (src.get("DATABASE_URL") or "").strip()
    if not database_url:
        raise RuntimeError("DATABASE_URL is required")

    public_origin = (src.get("APP_PUBLIC_ORIGIN") or "http://127.0.0.1:8000").strip().rstrip("/")
    parsed = urlsplit(public_origin)
    if parsed.scheme not in {"http", "https"} or not parsed.netloc:
        raise RuntimeError("APP_PUBLIC_ORIGIN must be a valid http(s) origin")

    session_key = (src.get("APP_SESSION_KEY") or "").strip()
    if len(session_key) < 16:
        raise RuntimeError("APP_SESSION_KEY must be at least 16 characters")

    dev_login = (src.get("AUTH_DEV_LOGIN") or "").strip().lower() in {"1", "true", "yes", "on"}
    if dev_login and not is_local_origin(public_origin):
        raise RuntimeError("AUTH_DEV_LOGIN is permitted only for http://localhost or http://127.0.0.1")

    google_client_id = (src.get("GOOGLE_CLIENT_ID") or "").strip()
    google_client_secret = (src.get("GOOGLE_CLIENT_SECRET") or "").strip()
    allowed_emails = _parse_email_set(src.get("AUTH_ALLOWED_EMAILS") or "")
    admin_emails = _parse_email_set(src.get("AUTH_ADMIN_EMAILS") or "")

    if not dev_login:
        if not google_client_id or not google_client_secret:
            raise RuntimeError("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET are required")
        if not allowed_emails:
            raise RuntimeError("AUTH_ALLOWED_EMAILS must contain at least one email address")

    session_days = int((src.get("AUTH_SESSION_DAYS") or "60").strip())
    if session_days < 1 or session_days > 365:
        raise RuntimeError("AUTH_SESSION_DAYS must be between 1 and 365")

    media_dir = Path((src.get("MEDIA_DIR") or ".local-media").strip()).resolve()
    default_web = Path(__file__).resolve().parent.parent / "web" / "build"
    web_dir = Path((src.get("WEB_DIR") or str(default_web)).strip()).resolve()

    max_upload_mb = int((src.get("MAX_UPLOAD_MB") or "1024").strip())
    gemini_api_key = (src.get("GEMINI_API_KEY") or "").strip()
    gemini_model = (src.get("GEMINI_MODEL") or "gemini-3.5-flash-lite").strip() or "gemini-3.5-flash-lite"
    ai_auto_raw = (src.get("AI_AUTO_ANALYZE") or "1").strip().lower()
    ai_auto_analyze = ai_auto_raw not in {"0", "false", "no", "off"}

    return Settings(
        database_url=database_url,
        public_origin=public_origin,
        session_key=session_key,
        google_client_id=google_client_id,
        google_client_secret=google_client_secret,
        allowed_emails=allowed_emails,
        admin_emails=admin_emails,
        session_days=session_days,
        media_dir=media_dir,
        web_dir=web_dir,
        app_name=(src.get("APP_NAME") or "Moving Manager").strip(),
        app_short_name=(src.get("APP_SHORT_NAME") or "Boxes").strip(),
        dev_login_enabled=dev_login,
        max_upload_bytes=max_upload_mb * 1024 * 1024,
        google_places_api_key=(src.get("GOOGLE_PLACES_API_KEY") or "").strip(),
        gemini_api_key=gemini_api_key,
        gemini_model=gemini_model,
        ai_auto_analyze=ai_auto_analyze,
    )
