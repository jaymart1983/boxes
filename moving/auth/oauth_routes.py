"""OAuth 2.1 discovery, /authorize consent, /token exchange, and Settings management APIs."""

from __future__ import annotations

import base64
import html
from typing import Any
from urllib.parse import urlencode

from fastapi import APIRouter, Depends, Form, HTTPException, Request, Response, status
from fastapi.responses import HTMLResponse, JSONResponse, RedirectResponse
from pydantic import BaseModel, Field

from moving.auth import oauth_config as cfg
from moving.auth import oauth_store as store
from moving.auth.deps import get_db, get_optional_user, get_settings, require_csrf, require_user
from moving.auth.sessions import UserSession, verify_same_origin
from moving.config import Settings
from moving.db import Database

router = APIRouter(tags=["oauth"])


@router.get("/.well-known/oauth-protected-resource/mcp")
@router.get("/.well-known/oauth-protected-resource")
def protected_resource_metadata(settings: Settings = Depends(get_settings)) -> dict[str, Any]:
    iss = cfg.issuer(settings.public_origin)
    return {
        "resource": cfg.resource_url(settings.public_origin),
        "authorization_servers": [iss],
        "bearer_methods_supported": ["header"],
        "scopes_supported": list(cfg.ALL_SCOPES),
    }


@router.get("/.well-known/oauth-authorization-server")
def authorization_server_metadata(settings: Settings = Depends(get_settings)) -> dict[str, Any]:
    iss = cfg.issuer(settings.public_origin)
    return {
        "issuer": iss,
        "authorization_endpoint": f"{iss}/authorize",
        "token_endpoint": f"{iss}/token",
        "response_types_supported": ["code"],
        "grant_types_supported": ["authorization_code", "refresh_token"],
        "code_challenge_methods_supported": ["S256"],
        "token_endpoint_auth_methods_supported": ["client_secret_basic", "client_secret_post", "none"],
        "scopes_supported": list(cfg.ALL_SCOPES),
        "client_id_metadata_document_supported": True,
    }


def _consent_page(
    *,
    app_name: str,
    user_email: str,
    client_name: str,
    client_id: str,
    redirect_uri: str,
    state: str,
    code_challenge: str,
    scopes: list[str],
    resource: str,
) -> HTMLResponse:
    scope_labels = {
        cfg.SCOPE_READ: "Read boxes, locations, dispositions, photos, and video keyframes",
        cfg.SCOPE_WRITE: "Create/update boxes, tag storage photos, and mint single-use upload tickets",
    }
    scope_items = "".join(
        f"<li><strong>{html.escape(s)}</strong> — {html.escape(scope_labels.get(s, s))}</li>"
        for s in scopes
    )
    hidden = "".join(
        f'<input type="hidden" name="{html.escape(k)}" value="{html.escape(v)}" />'
        for k, v in [
            ("client_id", client_id),
            ("redirect_uri", redirect_uri),
            ("state", state),
            ("code_challenge", code_challenge),
            ("scope", " ".join(scopes)),
            ("resource", resource),
        ]
    )
    body = f"""<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>Authorize {html.escape(client_name)} — {html.escape(app_name)}</title>
  <style>
    body {{ font-family: system-ui, -apple-system, sans-serif; background: #0f172a; color: #f8fafc;
           display: grid; place-items: center; min-height: 100vh; margin: 0; padding: 1.25rem; }}
    .card {{ width: 100%; max-width: 28rem; background: #1e293b; border: 1px solid #334155;
             border-radius: 1rem; padding: 1.75rem; box-shadow: 0 20px 40px rgba(0,0,0,.35); }}
    h1 {{ margin: 0 0 .5rem; font-size: 1.3rem; }}
    .sub {{ color: #94a3b8; font-size: .9rem; margin-bottom: 1rem; }}
    ul {{ padding-left: 1.2rem; color: #e2e8f0; line-height: 1.5; margin: 0 0 1.5rem; }}
    .actions {{ display: flex; gap: .75rem; }}
    button {{ flex: 1; padding: .75rem 1rem; border-radius: .65rem; border: 0; font-weight: 600; cursor: pointer; }}
    .approve {{ background: #22c55e; color: #052e16; }}
    .deny {{ background: #334155; color: #f8fafc; }}
  </style>
</head>
<body>
  <div class="card">
    <h1>Connect {html.escape(client_name)}</h1>
    <div class="sub">Signed in as {html.escape(user_email)} · {html.escape(app_name)} MCP</div>
    <p>This AI client is requesting access to your moving inventory:</p>
    <ul>{scope_items}</ul>
    <form method="post" action="/authorize">
      {hidden}
      <div class="actions">
        <button type="submit" name="decision" value="deny" class="deny">Deny</button>
        <button type="submit" name="decision" value="approve" class="approve">Approve</button>
      </div>
    </form>
  </div>
</body>
</html>"""
    return HTMLResponse(content=body, status_code=200)


@router.get("/authorize")
def oauth_authorize_get(
    request: Request,
    response_type: str = "",
    client_id: str = "",
    redirect_uri: str = "",
    code_challenge: str = "",
    code_challenge_method: str = "",
    scope: str = "",
    state: str = "",
    resource: str = "",
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession | None = Depends(get_optional_user),
) -> Response:
    if response_type != "code":
        raise HTTPException(status_code=400, detail="response_type must be 'code'.")
    if code_challenge_method != "S256" or not code_challenge:
        raise HTTPException(status_code=400, detail="PKCE S256 code_challenge is required.")
    if len(state) > cfg.MAX_STATE_LENGTH:
        raise HTTPException(status_code=400, detail="state parameter too long.")

    client = store.lookup_oauth_client(db, client_id)
    if not client:
        raise HTTPException(status_code=400, detail="Unknown OAuth client_id.")
    if not cfg.is_allowed_redirect_uri(
        redirect_uri,
        registered_uris=client["redirect_uris"],
        is_confidential=client["is_confidential"],
    ):
        raise HTTPException(status_code=400, detail="redirect_uri is not allowed for this client.")

    expected_res = cfg.normalize_resource(cfg.resource_url(settings.public_origin))
    req_res = cfg.normalize_resource(resource) if resource else expected_res
    if req_res != expected_res:
        raise HTTPException(status_code=400, detail="Invalid resource parameter.")

    if user is None:
        # Preserve full /authorize?... query across Google OIDC sign-in!
        next_url = request.url.path + (f"?{request.url.query}" if request.url.query else "")
        return RedirectResponse(
            url=f"/auth/google/start?{urlencode({'next': next_url})}",
            status_code=status.HTTP_302_FOUND,
        )

    scopes = cfg.parse_scopes(scope)
    return _consent_page(
        app_name=settings.app_name,
        user_email=user.email,
        client_name=client["client_name"],
        client_id=client_id,
        redirect_uri=redirect_uri,
        state=state,
        code_challenge=code_challenge,
        scopes=scopes,
        resource=expected_res,
    )


@router.post("/authorize")
def oauth_authorize_post(
    request: Request,
    decision: str = Form(...),
    client_id: str = Form(...),
    redirect_uri: str = Form(...),
    code_challenge: str = Form(...),
    scope: str = Form(default=""),
    state: str = Form(default=""),
    resource: str = Form(default=""),
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_user),
) -> Response:
    if not verify_same_origin(request, settings):
        raise HTTPException(status_code=403, detail="Cross-origin consent submission rejected.")

    client = store.lookup_oauth_client(db, client_id)
    if not client or not cfg.is_allowed_redirect_uri(
        redirect_uri,
        registered_uris=client["redirect_uris"],
        is_confidential=client["is_confidential"],
    ):
        raise HTTPException(status_code=400, detail="Invalid client or redirect_uri.")

    sep = "&" if "?" in redirect_uri else "?"
    if decision != "approve":
        params = {"error": "access_denied"}
        if state:
            params["state"] = state
        return RedirectResponse(url=f"{redirect_uri}{sep}{urlencode(params)}", status_code=302)

    if client["is_confidential"]:
        store.remember_redirect_uri(db, client_id, redirect_uri)

    scopes = cfg.parse_scopes(scope)
    expected_res = cfg.normalize_resource(resource or cfg.resource_url(settings.public_origin))
    code = store.issue_authorization_code(
        db,
        settings,
        client_id=client_id,
        user_id=user.user_id,
        redirect_uri=redirect_uri,
        code_challenge=code_challenge,
        scopes=scopes,
        resource=expected_res,
    )
    db.audit("user", str(user.user_id), "oauth.approved", {"client_id": client_id, "scopes": scopes})
    params = {"code": code}
    if state:
        params["state"] = state
    return RedirectResponse(url=f"{redirect_uri}{sep}{urlencode(params)}", status_code=302)


def _extract_basic_auth(request: Request) -> tuple[str | None, str | None]:
    auth = request.headers.get("authorization") or ""
    if not auth.lower().startswith("basic "):
        return None, None
    try:
        decoded = base64.b64decode(auth[6:].strip()).decode("utf-8")
        cid, secret = decoded.split(":", 1)
        return cid, secret
    except Exception:  # noqa: BLE001
        return None, None


@router.post("/token")
async def oauth_token(
    request: Request,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
) -> JSONResponse:
    form = await request.form()
    grant_type = str(form.get("grant_type") or "")
    basic_id, basic_secret = _extract_basic_auth(request)
    client_id = str(form.get("client_id") or basic_id or "")
    client_secret = str(form.get("client_secret") or basic_secret or "")

    client = store.lookup_oauth_client(db, client_id)
    if not client or not store.verify_client_secret(settings, client, client_secret or None):
        return JSONResponse(
            status_code=401,
            content={"error": "invalid_client", "error_description": "Client authentication failed."},
            headers={"Cache-Control": "no-store"},
        )

    if grant_type == "authorization_code":
        code = str(form.get("code") or "")
        redirect_uri = str(form.get("redirect_uri") or "")
        code_verifier = str(form.get("code_verifier") or "")
        tokens = store.exchange_authorization_code(
            db,
            settings,
            code=code,
            client_id=client_id,
            redirect_uri=redirect_uri,
            code_verifier=code_verifier,
        )
        if not tokens:
            return JSONResponse(
                status_code=400,
                content={"error": "invalid_grant", "error_description": "Invalid or expired authorization code."},
                headers={"Cache-Control": "no-store"},
            )
        return JSONResponse(content=tokens, headers={"Cache-Control": "no-store"})

    if grant_type == "refresh_token":
        refresh_token = str(form.get("refresh_token") or "")
        tokens = store.rotate_refresh_token(
            db,
            settings,
            refresh_token=refresh_token,
            client_id=client_id,
        )
        if not tokens:
            return JSONResponse(
                status_code=400,
                content={"error": "invalid_grant", "error_description": "Invalid or expired refresh token."},
                headers={"Cache-Control": "no-store"},
            )
        return JSONResponse(content=tokens, headers={"Cache-Control": "no-store"})

    return JSONResponse(
        status_code=400,
        content={"error": "unsupported_grant_type"},
        headers={"Cache-Control": "no-store"},
    )


# --- Settings APIs for managing Personal Access Tokens (Antigravity) & OAuth Clients (Gemini) ---


class CreatePatRequest(BaseModel):
    name: str = Field(min_length=1, max_length=100)
    scopes: list[str] = Field(default_factory=lambda: list(cfg.ALL_SCOPES))
    expires_days: int | None = Field(default=180, ge=1, le=730)


class CreateOAuthClientRequest(BaseModel):
    client_name: str = Field(min_length=1, max_length=100)
    redirect_uris: list[str] = Field(default_factory=list)


@router.get("/api/settings/tokens")
def get_pats(
    db: Database = Depends(get_db),
    user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    return {"tokens": store.list_personal_access_tokens(db, user.user_id)}


@router.post("/api/settings/tokens", status_code=status.HTTP_201_CREATED)
def post_pat(
    body: CreatePatRequest,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    created = store.create_personal_access_token(
        db,
        settings,
        user_id=user.user_id,
        name=body.name,
        scopes=body.scopes,
        expires_days=body.expires_days,
    )
    db.audit("user", str(user.user_id), "pat.created", {"name": body.name, "scopes": created["scopes"]})
    return created


@router.delete("/api/settings/tokens/{token_id}")
def delete_pat(
    token_id: int,
    db: Database = Depends(get_db),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    ok = store.revoke_personal_access_token(db, user_id=user.user_id, token_id=token_id)
    if not ok:
        raise HTTPException(status_code=404, detail="Token not found.")
    return {"ok": True}


@router.get("/api/settings/oauth-clients")
def get_oauth_clients(
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    _user: UserSession = Depends(require_user),
) -> dict[str, Any]:
    return {
        "mcp_url": cfg.resource_url(settings.public_origin),
        "clients": store.list_oauth_clients(db),
        "built_in_public_clients": [
            {"client_id": c.client_id, "client_name": c.client_name}
            for c in cfg.CIMD_ALLOWLIST.values()
        ],
    }


@router.post("/api/settings/oauth-clients", status_code=status.HTTP_201_CREATED)
def post_oauth_client(
    body: CreateOAuthClientRequest,
    db: Database = Depends(get_db),
    settings: Settings = Depends(get_settings),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    created = store.create_oauth_client(
        db,
        settings,
        client_name=body.client_name,
        redirect_uris=body.redirect_uris,
        user_id=user.user_id,
    )
    db.audit("user", str(user.user_id), "oauth.client.created", {"client_id": created["client_id"]})
    return created


@router.delete("/api/settings/oauth-clients/{client_id}")
def delete_oauth_client(
    client_id: str,
    db: Database = Depends(get_db),
    user: UserSession = Depends(require_csrf),
) -> dict[str, Any]:
    ok = store.revoke_oauth_client(db, client_id)
    if not ok:
        raise HTTPException(status_code=404, detail="OAuth client not found.")
    db.audit("user", str(user.user_id), "oauth.client.revoked", {"client_id": client_id})
    return {"ok": True}
