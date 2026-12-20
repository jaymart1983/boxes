# Boxes

Self-hosted moving and storage inventory web app & Android/iOS PWA designed for Unraid + Cloudflare Tunnel, with giant-number QR box labels, server-side Gemini multimodal photo/video cataloging, donated/sold tracking, Google OIDC sign-in, and an OAuth 2.1 + Bearer-token MCP server (`Boxes`) for Gemini and Antigravity.

## Key Features
- **Giant-Number Box Signs & Avery QR Labels:** Print high-contrast half-sheet signs or multi-size Avery labels with giant box numbers readable across a storage unit in wide overview photos, paired with QR codes for instant phone lookup.
- **Storage-Unit Photo Spatial Tagging:** Snap a wide overview photo of a storage wall, tag the visible giant box numbers (manually or via MCP), and every box automatically records its stack location and links directly to the wall photo.
- **Photos, Walkthrough Videos & Keyframes:** Upload photos and short narrated walkthrough videos directly from your phone or via single-use MCP upload tickets. Videos automatically extract poster thumbnails and evenly spaced keyframes via `ffmpeg`.
- **Donated / Sold / Loose Tracking:** Log non-box dispositions so you never hunt through dozens of boxes for something you already donated or sold.
- **AI Visual Detective via MCP (`/mcp`):** Full **OAuth 2.1** (Gemini & Claude) + **Personal Access Tokens** (Antigravity). Includes weighted full-text + `pg_trgm` fuzzy search, inline `get_photo`, 9-tile labeled `get_contact_sheet` scanning, spatial wall tagging, and 15-minute single-use `create_upload_ticket` URLs.
- **Federated Google Sign-In:** Sign in with Google (OIDC + PKCE + JWKS verification + strict host-`.env` email allowlist + immutable `sub` pinning).
- **Zero Open Ports & Domain Portable:** Hardened non-root container with embedded `cloudflared` and zero hardcoded domains.

## Quick Local Development
```bash
# 1. Start PostgreSQL 16
docker run --rm -d --name moving-pg -e POSTGRES_USER=moving -e POSTGRES_PASSWORD=dev -e POSTGRES_DB=moving -p 5432:5432 postgres:16-bookworm

# 2. Apply schema migration
docker exec -i moving-pg psql -U moving -d moving < db/migrations/0001_initial.sql

# 3. Build frontend PWA
cd web && npm install && npm run build && cd ..

# 4. Run backend with localhost-only dev login
DATABASE_URL=postgres://moving:dev@127.0.0.1:5432/moving \
APP_PUBLIC_ORIGIN=http://127.0.0.1:8000 \
APP_SESSION_KEY=local-dev-session-key-change-me \
AUTH_DEV_LOGIN=1 \
uv run uvicorn moving.main:app --factory --reload
```

See [`docs/SETUP.md`](docs/SETUP.md) for Unraid + Cloudflare Tunnel + Google OIDC + MCP production deployment.
