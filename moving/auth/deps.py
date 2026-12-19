"""FastAPI auth and app-state dependencies."""

from __future__ import annotations

from fastapi import Depends, HTTPException, Request, status

from moving.auth.google_oidc import GoogleOidcClient
from moving.auth.sessions import UserSession, lookup_session, verify_same_origin
from moving.config import Settings
from moving.db import Database


def get_settings(request: Request) -> Settings:
    return request.app.state.settings


def get_db(request: Request) -> Database:
    return request.app.state.db


def get_oidc_client(request: Request) -> GoogleOidcClient:
    return request.app.state.oidc_client


def get_optional_user(
    request: Request,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
) -> UserSession | None:
    raw = request.cookies.get(settings.session_cookie_name)
    return lookup_session(db, settings, raw)


def require_user(
    user: UserSession | None = Depends(get_optional_user),
) -> UserSession:
    if user is None:
        raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="Authentication required.")
    return user


def require_csrf(
    request: Request,
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_user),
) -> UserSession:
    if request.method in {"POST", "PUT", "PATCH", "DELETE"}:
        if not verify_same_origin(request, settings):
            raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="Cross-origin request rejected.")
    return user


def require_admin(user: UserSession = Depends(require_csrf)) -> UserSession:
    if user.role != "admin":
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="Admin role required.")
    return user
