# Self-Hosting & Setup Guide (Unraid + Cloudflare Tunnel + Google OIDC + MCP)

This guide covers deploying **Moving Management** on an Unraid (or any Linux Docker) server with zero open inbound ports, federated Google sign-in, and AI visual search via MCP for Gemini and Antigravity.

---

## 1. Create Host Directories on Unraid

```bash
mkdir -p /mnt/user/appdata/moving-management/{env,ops}
mkdir -p /mnt/cache/appdata/moving-management/pgdata
mkdir -p /mnt/main/data/moving-management/media
chmod 700 /mnt/user/appdata/moving-management/env

# The app container runs as non-root uid 10001 and writes photos/videos/keyframes to /data/media:
chown -R 10001:10001 /mnt/main/data/moving-management/media
```

Copy `ops/` from this repo into `/mnt/user/appdata/moving-management/ops/`, then create your host `.env` files (`chmod 600`):

```bash
cd /mnt/user/appdata/moving-management
for f in host db migrate app; do
  install -m 600 ops/env/${f}.env.example env/${f}.env
done
```

Generate strong random values on the host (never commit them):

```bash
openssl rand -hex 24      # POSTGRES_PASSWORD (put in db.env, migrate.env, app.env)
openssl rand -base64 32   # APP_SESSION_KEY (put in app.env)
```

---

## 2. Configure Cloudflare Tunnel (Zero Open Ports)

1. In Cloudflare Zero Trust → **Networks → Tunnels**, create a tunnel (e.g. `moving-management`).
2. Add a **Public Hostname**:
   - Subdomain/domain: `boxes.example.com` (your chosen hostname)
   - Service: `http://127.0.0.1:8000`
3. Copy the Tunnel Token into `TUNNEL_TOKEN=` in `env/app.env`.
4. Set `APP_PUBLIC_ORIGIN=https://boxes.example.com` in `env/app.env`.

---

## 3. Configure "Sign in with Google" (Google OIDC)

1. Open [Google Cloud Console](https://console.cloud.google.com/) → **APIs & Services → Credentials**.
2. Create (or reuse your homelab) **OAuth 2.0 Client ID** of type **Web application**.
3. Add the Authorized Redirect URI:
   - `https://boxes.example.com/auth/google/callback`
4. Put `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` into `env/app.env`.
5. Set your household allowlist in `env/app.env`:
   ```ini
   AUTH_ALLOWED_EMAILS=user1@example.com,user2@example.com
   AUTH_ADMIN_EMAILS=user1@example.com
   ```
   Only these Google accounts can sign in; all others receive `403 Forbidden`.

---

## 4. Deploy & Run Migrations

```bash
cd /mnt/user/appdata/moving-management/ops
./deploy.sh
```

`deploy.sh` pulls the GHCR image, starts PostgreSQL 16, applies `dbmate` migrations, starts the hardened `app` container (with embedded `cloudflared`), and verifies `/healthz`.

---

## 5. Install the PWA on Android & iOS

- **Android (Chrome):** Visit `https://boxes.example.com`, sign in with Google, then tap **Install App** (or menu → *Add to Home screen*). Web NFC reading/writing and camera QR scanning work directly inside the PWA.
- **iOS (Safari):** Visit `https://boxes.example.com`, sign in with Google, tap **Share → Add to Home Screen**.
  - **QR Codes:** Scan with either the built-in iPhone Camera app or the PWA's **Scan** tab.
  - **NFC Stickers:** Program NTAG213/215/216 stickers with the box URL (use the **Copy Tag URL** button in Box Detail + *NFC Tools* on iOS, or program stickers directly from an Android phone). Once written, simply tap the top of any iPhone XS+ to the sticker to open the box!

---

## 6. Connect AI Clients via MCP (`/mcp`)

Open **Settings** (`/settings`) in the app:

### Antigravity (Bearer Personal Access Token + Direct Video/Photo Uploads)
1. Under **Personal Access Tokens**, create a token named `Antigravity` with `moving:read` + `moving:write`.
2. Configure your MCP client to connect to `https://boxes.example.com/mcp` with header:
   ```
   Authorization: Bearer mm_pat_...
   ```
3. To upload a photo or walkthrough video into a box or storage wall:
   - Call MCP tool `create_upload_ticket(target_scope="box", box_ref="42", media_kind="video", caption=..., transcript=..., visual_notes=...)`.
   - `PUT` the file bytes directly to the returned single-use `upload_url`. The server automatically generates thumbnails and extracts video keyframes via `ffmpeg`.

### Gemini (OAuth 2.1)
1. Under **OAuth 2.1 Clients**, click **Create OAuth Client** (e.g. `Gemini`) and copy the `client_id` and `client_secret`.
2. Add a custom MCP connector pointing to `https://boxes.example.com/mcp` using OAuth 2.1 with that Client ID and Client Secret.
3. When redirected to `/authorize`, sign in with Google (if prompted) and click **Approve**.

### Claude (Built-in CIMD OAuth 2.1)
Claude's pinned Client ID Metadata Document (`https://claude.ai/oauth/mcp-oauth-client-metadata`) is supported out of the box—just point Claude at `https://boxes.example.com/mcp`.

---

## 7. Switching Domains Later (Zero Broken QR/NFC Stickers!)

When you switch from an initial subdomain to a new family domain:
1. Add the new Public Hostname in Cloudflare Tunnel (`boxes.newdomain.com` → `http://127.0.0.1:8000`).
2. Add `https://boxes.newdomain.com/auth/google/callback` to your Google OAuth Client's Authorized Redirect URIs.
3. Update `APP_PUBLIC_ORIGIN=https://boxes.newdomain.com` in `env/app.env` and restart the `app` container.
4. Add a **Cloudflare Redirect Rule** (`308 Permanent Redirect`) forwarding `https://boxes.olddomain.com/*` → `https://boxes.newdomain.com/$1`.
   - Every previously printed QR code and written NFC sticker automatically forwards straight to the new domain, and the PWA's in-app scanner also accepts `/b/*` and `/t/*` from any host.

---

## 8. Backups

Run `ops/backup.sh` via Unraid User Scripts (e.g. nightly) to create compressed `pg_dump` backups and rsync `/mnt/main/data/moving-management/media` to your backup pool or Synology NAS.
