"""HTTP security headers middleware."""

from __future__ import annotations

from starlette.middleware.base import BaseHTTPMiddleware
from starlette.requests import Request
from starlette.responses import Response


class SecurityHeadersMiddleware(BaseHTTPMiddleware):
    """Add strict security headers and self-contained CSP to every response."""

    def __init__(self, app, *, is_https: bool) -> None:
        super().__init__(app)
        self._is_https = is_https

    async def dispatch(self, request: Request, call_next) -> Response:
        response = await call_next(request)
        response.headers.setdefault("X-Content-Type-Options", "nosniff")
        response.headers.setdefault("X-Frame-Options", "DENY")
        response.headers.setdefault("Referrer-Policy", "strict-origin-when-cross-origin")
        response.headers.setdefault("Permissions-Policy", "camera=(self), microphone=(self), geolocation=(self)")
        if self._is_https:
            response.headers.setdefault(
                "Strict-Transport-Security", "max-age=31536000; includeSubDomains"
            )
        # Allow inline styles for Svelte scoped CSS and print layouts; scripts remain self-only.
        form_action = "" if request.url.path == "/authorize" else "; form-action 'self' https://accounts.google.com"
        csp = (
            "default-src 'self'; "
            "script-src 'self'; "
            "style-src 'self' 'unsafe-inline'; "
            "img-src 'self' data: blob: https://lh3.googleusercontent.com https://tile.openstreetmap.org https://*.tile.openstreetmap.org; "
            "media-src 'self' blob:; "
            "connect-src 'self'; "
            "font-src 'self'; "
            "worker-src 'self'; "
            "manifest-src 'self'; "
            "frame-ancestors 'none'; "
            "base-uri 'self'"
            f"{form_action}"
        )
        response.headers.setdefault("Content-Security-Policy", csp)
        return response
