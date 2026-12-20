"""Human authentication routes (Google OIDC + session management + localhost dev escape hatch)."""

from __future__ import annotations

import html

from fastapi import APIRouter, Depends, HTTPException, Query, Request, Response, status
from fastapi.responses import HTMLResponse, RedirectResponse
from pydantic import BaseModel

from moving.auth.crypto import sanitize_next_path
from moving.auth.deps import get_db, get_oidc_client, get_optional_user, get_settings, require_csrf
from moving.auth.google_oidc import GoogleIdentity, GoogleOidcClient, OidcError, resolve_or_provision_user
from moving.auth.sessions import (
    UserSession,
    clear_session_cookie,
    create_session,
    revoke_all_user_sessions,
    revoke_session_by_token,
    set_session_cookie,
)
from moving.config import Settings, is_local_origin
from moving.db import Database

router = APIRouter(tags=["auth"])


def _error_page(title: str, message: str, *, status_code: int) -> HTMLResponse:
    safe_title = html.escape(title)
    safe_msg = html.escape(message)
    body = f"""<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>{safe_title}</title>
  <style>
    body {{ font-family: system-ui, -apple-system, sans-serif; background: #0f172a; color: #f8fafc;
           display: grid; place-items: center; min-height: 100vh; margin: 0; padding: 1.5rem; }}
    .card {{ max-width: 28rem; background: #1e293b; border: 1px solid #334155; border-radius: 1rem;
             padding: 1.75rem; box-shadow: 0 20px 40px rgba(0,0,0,.35); }}
    h1 {{ margin: 0 0 .75rem; font-size: 1.25rem; }}
    p {{ margin: 0 0 1.25rem; color: #cbd5e1; line-height: 1.5; }}
    a {{ display: inline-block; background: #38bdf8; color: #0f172a; font-weight: 600;
         padding: .6rem 1rem; border-radius: .6rem; text-decoration: none; }}
  </style>
</head>
<body>
  <div class="card">
    <h1>{safe_title}</h1>
    <p>{safe_msg}</p>
    <a href="/">Return home</a>
  </div>
</body>
</html>"""
    return HTMLResponse(content=body, status_code=status_code)


@router.get("/auth/google/start")
def google_start(
    next: str = Query(default="/"),
    db: Database = Depends(get_db),
    oidc: GoogleOidcClient = Depends(get_oidc_client),
) -> Response:
    try:
        url = oidc.start_authorization(db, next_path=next)
    except OidcError as exc:
        return _error_page("Sign-in unavailable", str(exc), status_code=exc.status_code)
    return RedirectResponse(url=url, status_code=status.HTTP_302_FOUND)


@router.get("/auth/google/callback")
async def google_callback(
    request: Request,
    code: str | None = None,
    state: str | None = None,
    error: str | None = None,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    oidc: GoogleOidcClient = Depends(get_oidc_client),
) -> Response:
    if error:
        return _error_page("Google sign-in canceled", f"Google returned: {error}", status_code=400)
    if not code or not state:
        return _error_page("Invalid callback", "Missing authorization code or state.", status_code=400)
    try:
        identity, next_path = await oidc.complete_callback(db, code=code, state=state)
        user = resolve_or_provision_user(db, settings, identity)
    except OidcError as exc:
        return _error_page("Access denied" if exc.status_code == 403 else "Sign-in failed", str(exc), status_code=exc.status_code)

    raw_token, _ = create_session(
        db,
        settings,
        user_id=int(user["id"]),
        user_agent=request.headers.get("user-agent", ""),
    )
    resp = RedirectResponse(url=next_path, status_code=status.HTTP_303_SEE_OTHER)
    set_session_cookie(resp, settings, raw_token)
    db.audit("user", str(user["id"]), "auth.google.login", {"email": user["email"]})
    return resp


@router.get("/api/auth/me")
def auth_me(
    user: UserSession | None = Depends(get_optional_user),
    settings: Settings = Depends(get_settings),
) -> dict:
    return {
        "authenticated": user is not None,
        "google_enabled": bool(settings.google_client_id and settings.google_client_secret),
        "dev_login_enabled": settings.dev_login_enabled,
        "ai_enabled": settings.ai_enabled,
        "ai_auto_analyze": bool(settings.ai_enabled and settings.ai_auto_analyze),
        "ai_model": settings.gemini_model if settings.ai_enabled else "",
        "public_origin": settings.public_origin,
        "app_name": settings.app_name,
        "user": None
        if user is None
        else {
            "id": user.user_id,
            "email": user.email,
            "display_name": user.display_name,
            "avatar_url": user.avatar_url,
            "role": user.role,
        },
    }


@router.post("/api/auth/logout")
def auth_logout(
    request: Request,
    response: Response,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict:
    raw = request.cookies.get(settings.session_cookie_name)
    revoke_session_by_token(db, settings, raw)
    clear_session_cookie(response, settings)
    db.audit("user", str(user.user_id), "auth.logout")
    return {"ok": True}


@router.post("/api/auth/logout-all")
def auth_logout_all(
    response: Response,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict:
    revoke_all_user_sessions(db, user.user_id)
    clear_session_cookie(response, settings)
    db.audit("user", str(user.user_id), "auth.logout_all")
    return {"ok": True}


class DevLoginRequest(BaseModel):
    email: str = "dev@example.com"
    display_name: str = "Local Dev User"
    next: str = "/"


@router.post("/api/auth/dev-login")
def auth_dev_login(
    body: DevLoginRequest,
    request: Request,
    response: Response,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
) -> dict:
    """Localhost-only test/dev login helper; strictly disabled in production."""
    if not settings.dev_login_enabled or not is_local_origin(settings.public_origin):
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Not found.")

    email = body.email.strip().lower()
    identity = GoogleIdentity(
        sub=f"dev-sub:{email}",
        email=email,
        display_name=body.display_name.strip() or email.split("@", 1)[0],
        avatar_url="",
    )
    # In dev mode, if allowlist is empty, allow any local test email; otherwise enforce allowlist.
    if settings.allowed_emails:
        try:
            user = resolve_or_provision_user(db, settings, identity)
        except OidcError as exc:
            raise HTTPException(status_code=exc.status_code, detail=str(exc)) from exc
    else:
        existing = db.fetch_one("SELECT * FROM app_user WHERE email = %s", (email,))
        if existing:
            user = existing
        else:
            user = db.fetch_one(
                """
                INSERT INTO app_user (google_sub, email, display_name, role)
                VALUES (%s, %s, %s, 'admin')
                RETURNING *
                """,
                (identity.sub, email, identity.display_name),
            )
            assert user is not None

    raw_token, _ = create_session(
        db,
        settings,
        user_id=int(user["id"]),
        user_agent=request.headers.get("user-agent", "dev-login"),
    )
    set_session_cookie(response, settings, raw_token)
    return {
        "ok": True,
        "next": sanitize_next_path(body.next),
        "user": {
            "id": int(user["id"]),
            "email": user["email"],
            "display_name": user["display_name"],
            "role": user["role"],
        },
    }
