# Boxes

Self-hosted moving and storage inventory web app & Android/iOS PWA built on **`homelab-ops/platform`** (**Go + CSS `@layer` + SvelteKit 5 + `@mwap/ui` + PostgreSQL 16 + Cloudflare Tunnel**), featuring giant-number Avery QR labels, 16 MB chunked video uploads, server-side Gemini multimodal photo/video cataloging, donated/sold tracking, Google OIDC + federated Ed25519 SSO sign-in, optional Cloudflare Turnstile, and a 1-click OAuth 2.1 + Bearer-token MCP server (`Boxes`) with interactive `ui://` MCP Apps.

## Key Features
- **Single Lightweight Go Binary + Embedded SvelteKit 5 PWA:** Low RAM footprint, non-root `read_only` container with dedicated `cloudflared` sidecar and zero published host ports.
- **Giant-Number Box Signs & Avery QR Labels:** Print high-contrast half-sheet signs or multi-size Avery labels with giant box numbers readable across a storage unit, paired with QR codes for instant phone lookup.
- **16 MB Chunked Resumable Uploads + Server-Side AI Cataloging:** Upload large phone walkthrough videos over Cloudflare, automatically shrink oversized raw clips via `ffmpeg`, extract keyframes, transcribe spoken narration, and catalog items with Gemini (`gemini-3.5-flash-lite`) with a live `/progress` queue.
- **Storage Facilities & Wall Photo Spatial Tagging:** Look up nearby storage facilities on a map, snap wide overview photos of stacked boxes, and tag visible giant box numbers so every box records its exact shelf spot.
- **Donated / Sold / Loose Tracking:** Picture-driven capture for items you donated, sold, or kept loose.
- **1-Click OAuth 2.1 MCP (`/mcp`) + Interactive `ui://` MCP Apps:** Full OAuth 2.1 + pending-until-approved RFC 7591 DCR (Gemini & Claude) and Personal Access Tokens (`boxes_pat_*` for Antigravity/CLI), advertising `Boxes` icons, fuzzy search, inline `get_photo`, 9-tile `get_contact_sheet`, and `ui://` inspector cards.
- **CSS `@layer` Design System:** Light / Dark / System mode, 6 WCAG 2.1 AA accent presets, canvas tint, zero-FOUC pre-paint theming, and native `<dialog>` modals.

## Quick Local Development
```bash
# 1. Start PostgreSQL 16 and apply migrations
docker run --rm -d --name boxes-pg -e POSTGRES_USER=moving -e POSTGRES_PASSWORD=dev -e POSTGRES_DB=moving -p 5432:5432 postgres:16-bookworm
dbmate --url "postgres://moving:dev@127.0.0.1:5432/moving?sslmode=disable" --migrations-dir db/migrations up

# 2. Build SvelteKit 5 PWA
npm --prefix web ci && npm --prefix web run build

# 3. Run Go backend with localhost-only dev login
APP_SLUG=boxes \
APP_NAME=Boxes \
APP_PUBLIC_ORIGIN=http://127.0.0.1:8080 \
APP_SESSION_KEY=local-dev-session-key-at-least-32-chars \
AUTH_DEV_LOGIN=1 \
DATABASE_URL="postgres://moving:dev@127.0.0.1:5432/moving?sslmode=disable" \
go run -mod=vendor ./cmd/boxes
```

See [`docs/SETUP.md`](docs/SETUP.md) for Unraid + Cloudflare Tunnel sidecar + Google OIDC + MCP production deployment.
