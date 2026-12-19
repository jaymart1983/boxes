# Agent Guide — Moving Management

Moving Management is a self-hosted moving and storage inventory **web app + Android/iOS PWA** built with FastAPI, PostgreSQL 16, and SvelteKit (`adapter-static`), deployed on Unraid behind an embedded Cloudflare Tunnel (`cloudflared`) with zero published host ports.

- Cross-app authentication follows `homelab-ops/docs/auth-spec.md` (Google OIDC + host-`.env` email allowlist + immutable `sub` pinning + long-lived `HttpOnly` sessions + OAuth 2.1 & Personal Bearer Tokens for `/mcp`).
- See [`docs/SETUP.md`](docs/SETUP.md) for deployment, Cloudflare Tunnel, Google OIDC, Gemini/Antigravity MCP setup, and domain migration instructions.

## 1. Public Repo & Privacy Rules
- This repository is **public**.
- Never commit personal emails, personal domain names, Google OAuth credentials, Cloudflare Tunnel tokens, LAN/Tailscale IPs, or `.env` files.
- All `.env.example` templates under `ops/env/` must use generic placeholders (`example.com`, empty secrets).
- CI runs exclusively on **GitHub-hosted runners (`ubuntu-latest`)**—never attach a self-hosted LAN runner to this repo.

## 2. Security Invariants
- **Fail-closed auth:** Production startup requires `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `APP_SESSION_KEY`, and a non-empty `AUTH_ALLOWED_EMAILS`. `AUTH_DEV_LOGIN=1` is strictly rejected unless `APP_PUBLIC_ORIGIN` is `http://127.0.0.1` or `http://localhost`.
- **No raw HTML injection in PWA:** Never use `{@html}`, `innerHTML`, `outerHTML`, or `insertAdjacentHTML` in `web/src/`.
- **Hashed tokens at rest:** Session tokens, OAuth codes/access/refresh tokens, Personal Access Tokens, and one-time upload tickets are stored only as HMAC-SHA256 digests (`APP_SESSION_KEY`).
- **Safe media paths:** All media files live under `MEDIA_DIR` using server-generated UUID paths; never trust user-supplied filenames for filesystem paths.
- **Domain portability:** Never hardcode hostnames. `APP_PUBLIC_ORIGIN` drives OIDC callbacks, MCP OAuth issuer/resource, and QR/NFC URLs.

## 3. Running Checks Locally
- Backend lint & tests (requires PostgreSQL 16 via `DATABASE_URL` or Docker):
  - `uv run ruff check moving tests`
  - `uv run pytest`
- Frontend checks & build:
  - `cd web && npm run lint && npm run check && npm run build`
- Container build:
  - `docker build -t moving-management:local .`
