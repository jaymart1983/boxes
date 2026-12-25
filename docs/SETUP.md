# Self-Hosting & Setup Guide (Unraid + Cloudflare Tunnel Sidecar + Google OIDC + MCP)

This guide covers deploying **Boxes** (`jaymart1983/boxes`) on Unraid (or any Linux Docker host) aligned with `homelab-ops/platform` and `homelab-ops` standards: zero open inbound ports, dedicated `cloudflared` sidecar, `BOXES_*` host env bridge, federated Google Sign-In + Ed25519 SSO handoff, optional Cloudflare Turnstile, and 1-click OAuth 2.1 MCP.

---

## 1. Create Host Directories on Unraid

```bash
mkdir -p /mnt/user/appdata/boxes/{env,ops}
mkdir -p /mnt/cache/appdata/boxes/pgdata
mkdir -p /mnt/main/data/boxes/media
mkdir -p /mnt/main/backups/boxes
chmod 700 /mnt/user/appdata/boxes/env

# The app container runs as non-root uid 10001 and writes photos/videos/keyframes to /data/media:
chown -R 10001:10001 /mnt/main/data/boxes/media
```

Copy `ops/` from this repo into `/mnt/user/appdata/boxes/ops/`, then create `/mnt/user/appdata/boxes/env/boxes.env` (`chmod 600`):

```bash
install -m 600 /mnt/user/appdata/boxes/ops/env/boxes.env.example /mnt/user/appdata/boxes/env/boxes.env
```

Generate strong random values on the host (never commit them):

```bash
openssl rand -hex 24      # BOXES_DB_PASSWORD
openssl rand -base64 32   # BOXES_SESSION_SECRET (>= 32 bytes)
```

---

## 2. Configure Cloudflare Tunnel (Dedicated Sidecar, Zero Open Ports)

1. In Cloudflare Zero Trust → **Networks → Tunnels**, create a tunnel for `boxes`.
2. Add a **Public Hostname**:
   - Hostname: `boxes.example.com`
   - Service: `http://app:8080`
3. Ensure Cloudflare Cache Rules bypass edge caching for `/mcp`, `/auth/*`, `/authorize`, `/token`, `/register`, `/revoke`, `/.well-known/*`, and `/api/*`.
4. Do **not** place Cloudflare Access in front of `/mcp` or `/.well-known/*` (MCP clients require the native RFC 9728 `401` challenge).
5. Put the Tunnel Token into `BOXES_CLOUDFLARE_TUNNEL_TOKEN` and `https://boxes.example.com` into `BOXES_APP_URL` in `/mnt/user/appdata/boxes/env/boxes.env`.

---

## 3. Configure "Sign in with Google" (Google OIDC)

1. Open [Google Cloud Console](https://console.cloud.google.com/) → **APIs & Services → Credentials**.
2. Use the shared Homelab **OAuth 2.0 Client ID** (Web application).
3. Add Authorized Redirect URI:
   - `https://boxes.example.com/auth/google/callback`
4. Store `HOMELAB_GOOGLE_CLIENT_ID` and `HOMELAB_GOOGLE_CLIENT_SECRET` in your host's shared OAuth env file (`HOMELAB_GOOGLE_OAUTH_ENV`, defaulting to `homelab-google-oauth.env` alongside the app's parent directory, or directly in `boxes.env` for standalone installs), and set `BOXES_AUTH_ALLOWED_EMAILS` and `BOXES_AUTH_ADMIN_EMAILS` in `boxes.env`.
5. *(Optional)* Configure `BOXES_AUTH_DEFAULT_ROLE` (default `member`; first user on a fresh deployment is bootstrapped as `admin`) and `BOXES_AUTH_PROFILE_FIELDS` (e.g. `about_me,phone,address`) for user profiles. To enable federated Ed25519 SSO handoff, Cloudflare Turnstile on human sign-in, or central MCP Gateway federation, configure `BOXES_AUTH_SSO_TRUSTED_ISSUERS`, `BOXES_AUTH_SSO_APPS`, `BOXES_TURNSTILE_SITE_KEY`, `BOXES_TURNSTILE_SECRET_KEY`, and `BOXES_MCP_GATEWAY_ISSUER` in `boxes.env`.

---

## 4. Deploy & Run Migrations

```bash
/mnt/user/appdata/boxes/ops/deploy.sh
```

`deploy.sh` pulls `ghcr.io/jaymart1983/boxes:main`, starts PostgreSQL 16, applies `dbmate` migrations (including the 5 least-privilege roles and `auth` schema), starts `app` and `cloudflared`, and verifies `/healthz`.

---

## 5. Connect AI Clients via 1-Click MCP (`/mcp`)

Point **Gemini, Claude, or Antigravity** at `https://boxes.example.com/mcp`:
- **Gemini / Claude:** Start the MCP connection → sign in with Google → click **Approve & Connect**. Tokens use `boxes_at_` / `boxes_rt_`.
- **Antigravity / CLI:** Open **Settings → Advanced → Personal Access Tokens**, mint a `boxes_pat_...` token, and store it as `BOXES_MCP_TOKEN`.

---

## 6. Backups

Schedule `/mnt/user/appdata/boxes/ops/backup.sh` via Unraid User Scripts (nightly) to create compressed `pg_dump` archives and rsync `/mnt/main/data/boxes/media` into `/mnt/main/backups/boxes/`.
