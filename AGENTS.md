# Agent Guide — Boxes

Boxes (`jaymart1983/boxes`) is a self-hosted moving and storage inventory **web app + Android/iOS PWA** built on [`modular-web-app-platform`](https://github.com/jaymart1983/modular-web-app-platform) (**Go + CSS `@layer` + SvelteKit 5 + PostgreSQL 16 + dedicated `cloudflared` sidecar**), aligned with `homelab-ops/docs/` standards.

- Cross-app standards: `homelab-ops/docs/app-standards.md`, `domain-spec.md`, `auth-spec.md`, `mcp-spec.md`.
- See [`docs/SETUP.md`](docs/SETUP.md) for deployment, Cloudflare Tunnel sidecar, Google OIDC, Gemini/Antigravity 1-click MCP setup, and backups.

## 1. Public Repo & Privacy Rules
- This repository is **public**.
- Never commit personal emails, personal domain names, Google OAuth credentials, Cloudflare Tunnel tokens, LAN/Tailscale IPs, or real `.env` files.
- `ops/env/boxes.env.example` must use generic placeholders (`example.com`, empty secrets).
- CI runs exclusively on **GitHub-hosted runners (`ubuntu-latest`)**—never attach a self-hosted LAN runner to this repo.

## 2. Security Invariants
- **Fail-closed auth (`pkg/auth`):** Production startup requires `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `APP_SESSION_KEY` (≥32 bytes), and a non-empty `AUTH_ALLOWED_EMAILS`. `AUTH_DEV_LOGIN=1` is rejected unless `APP_PUBLIC_ORIGIN` is `http://127.0.0.1` or `http://localhost`.
- **No raw HTML injection in PWA:** Never use `{@html}`, `innerHTML`, `outerHTML`, or `insertAdjacentHTML` in `web/src/`.
- **Hashed tokens at rest:** Session tokens, OAuth codes/access/refresh tokens, Personal Access Tokens (`boxes_pat_*`), and one-time upload tickets are stored only as HMAC-SHA256 digests (`APP_SESSION_KEY`).
- **5-Role Postgres Isolation:** `boxes_readonly` and `boxes_explorer` MUST have zero privileges on schema `auth`.
- **Safe media paths:** All media files live under `MEDIA_DIR` using server-generated UUID paths; never trust user-supplied filenames for filesystem paths.
- **Domain portability:** Never hardcode hostnames. `APP_PUBLIC_ORIGIN` drives OIDC callbacks, MCP OAuth issuer/resource, `serverInfo.icons`, and QR URLs.

## 3. Running Checks Locally
- Frontend contrast, lint, typecheck & build:
  - `npm --prefix web run test:contrast && npm --prefix web run lint && npm --prefix web run check && npm --prefix web run build`
- Go backend vet & race tests (set `TEST_DATABASE_URL` for full Postgres integration tests):
  - `go vet -mod=vendor ./...`
  - `go test -mod=vendor -race ./...`
- Container build:
  - `docker build -t boxes:local .`
