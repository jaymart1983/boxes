"""FastAPI application factory, lifespan management, /mcp route, and SPA static hosting."""

from __future__ import annotations

import json
import os
from collections.abc import AsyncIterator
from concurrent.futures import ThreadPoolExecutor
from contextlib import asynccontextmanager
from pathlib import Path

from fastapi import FastAPI
from starlette.exceptions import HTTPException as StarletteHTTPException
from starlette.responses import Response
from starlette.staticfiles import StaticFiles
from starlette.types import Scope

from moving import __version__
from moving.api import boxes, dispositions, locations, media, search, uploads
from moving.auth import oauth_routes
from moving.auth import routes as auth_routes
from moving.auth.google_oidc import GoogleOidcClient
from moving.config import Settings, load_settings
from moving.db import Database
from moving.mcp.server import McpEndpoint
from moving.media.storage import MediaStorage
from moving.security import SecurityHeadersMiddleware

INDEX_CACHE = "no-cache"
IMMUTABLE_CACHE = "public, max-age=31536000, immutable"


class SpaStaticFiles(StaticFiles):
    """Serve SvelteKit static build with SPA fallback for client routes."""

    _NO_FALLBACK = (
        "api",
        "auth",
        "_app",
        ".well-known",
        "mcp",
        "authorize",
        "token",
        "register",
        "healthz",
        "share-target",
    )

    def __init__(self, *args: object, app_name: str, app_short_name: str, **kwargs: object) -> None:
        super().__init__(*args, **kwargs)  # type: ignore[arg-type]
        self._app_name = app_name
        self._app_short_name = app_short_name

    def _no_fallback(self, path: str) -> bool:
        clean = path.replace("\\", "/").strip("/")
        first = clean.split("/", 1)[0]
        return first in self._NO_FALLBACK

    async def get_response(self, path: str, scope: Scope):  # type: ignore[override]
        try:
            return await super().get_response(path, scope)
        except StarletteHTTPException as exc:
            if exc.status_code != 404 or self._no_fallback(path):
                raise
            return await super().get_response("index.html", scope)

    def file_response(  # type: ignore[override]
        self,
        full_path: str | os.PathLike[str],
        stat_result: os.stat_result,
        scope: Scope,
        status_code: int = 200,
    ) -> Response:
        file = Path(full_path)
        if file.name == "manifest.webmanifest":
            text = file.read_text(encoding="utf-8")
            body = text.replace('"name": "Moving Manager"', f'"name": {json.dumps(self._app_name)}').replace(
                '"short_name": "Boxes"', f'"short_name": {json.dumps(self._app_short_name)}'
            )
            return Response(
                body,
                status_code=status_code,
                media_type="application/manifest+json",
                headers={"Cache-Control": INDEX_CACHE},
            )
        response = super().file_response(full_path, stat_result, scope, status_code)
        if file.suffix == ".html" or file.name == "sw.js":
            response.headers["Cache-Control"] = INDEX_CACHE
        elif "_app/immutable" in "/".join(file.parts):
            response.headers["Cache-Control"] = IMMUTABLE_CACHE
        return response


def create_app(
    settings: Settings | None = None,
    *,
    oidc_client: GoogleOidcClient | None = None,
) -> FastAPI:
    cfg = settings or load_settings()
    mcp_endpoint = McpEndpoint()

    @asynccontextmanager
    async def lifespan(app: FastAPI) -> AsyncIterator[None]:
        db = Database(cfg.database_url)
        db.open()
        storage = MediaStorage(cfg.media_dir)
        storage.ensure_dirs()
        ai_executor = ThreadPoolExecutor(max_workers=2, thread_name_prefix="moving-ai")

        app.state.settings = cfg
        app.state.db = db
        app.state.media_storage = storage
        app.state.oidc_client = oidc_client or GoogleOidcClient(cfg)
        app.state.ai_executor = ai_executor

        try:
            async with mcp_endpoint.running(cfg.public_origin):
                yield
        finally:
            ai_executor.shutdown(wait=False, cancel_futures=False)
            db.close()

    app = FastAPI(
        title=cfg.app_name,
        version=__version__,
        docs_url=None,
        redoc_url=None,
        openapi_url=None,
        lifespan=lifespan,
    )
    app.add_middleware(SecurityHeadersMiddleware, is_https=cfg.is_https)

    @app.get("/healthz")
    def healthz() -> dict[str, str]:
        row = app.state.db.fetch_one("SELECT 1 AS ok")
        return {"status": "ok" if row else "degraded", "version": __version__}

    app.include_router(auth_routes.router)
    app.include_router(oauth_routes.router)
    app.include_router(locations.router)
    app.include_router(boxes.router)
    app.include_router(dispositions.router)
    app.include_router(media.router)
    app.include_router(media.share_router)
    app.include_router(uploads.router)
    app.include_router(search.router)
    app.router.routes.append(mcp_endpoint.route())

    if cfg.web_dir.is_dir():
        app.mount(
            "/",
            SpaStaticFiles(
                directory=str(cfg.web_dir),
                html=True,
                app_name=cfg.app_name,
                app_short_name=cfg.app_short_name,
            ),
            name="spa",
        )

    return app


def _lazy_app() -> FastAPI:
    return create_app()


# Uvicorn entry point: uvicorn moving.main:app --factory
app = _lazy_app
