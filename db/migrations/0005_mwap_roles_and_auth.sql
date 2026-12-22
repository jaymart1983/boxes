-- migrate:up
-- Align Boxes with modular-web-app-platform: 5 least-privilege roles + isolated auth schema.
CREATE EXTENSION IF NOT EXISTS pgcrypto;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_owner') THEN
        CREATE ROLE boxes_owner NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_app') THEN
        CREATE ROLE boxes_app NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_worker') THEN
        CREATE ROLE boxes_worker NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_explorer') THEN
        CREATE ROLE boxes_explorer NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_readonly') THEN
        CREATE ROLE boxes_readonly NOLOGIN;
    END IF;
END
$$;

CREATE SCHEMA IF NOT EXISTS auth AUTHORIZATION boxes_owner;
CREATE SCHEMA IF NOT EXISTS platform AUTHORIZATION boxes_owner;
CREATE SCHEMA IF NOT EXISTS core AUTHORIZATION boxes_owner;

REVOKE ALL ON SCHEMA auth FROM PUBLIC, boxes_explorer, boxes_readonly;
GRANT USAGE ON SCHEMA auth TO boxes_app;

REVOKE ALL ON SCHEMA platform FROM PUBLIC;
GRANT USAGE ON SCHEMA platform TO boxes_app, boxes_worker;

REVOKE ALL ON SCHEMA core FROM PUBLIC;
GRANT USAGE ON SCHEMA core TO boxes_app, boxes_worker, boxes_explorer, boxes_readonly;

-- Canonical mwap auth & MCP tables (zero privileges for readonly/explorer roles).
CREATE TABLE IF NOT EXISTS auth.users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    google_sub TEXT UNIQUE,
    email TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.users OWNER TO boxes_owner;
COMMENT ON TABLE auth.users IS 'Allowlisted household users pinned to immutable Google OIDC sub.';

CREATE TABLE IF NOT EXISTS auth.sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    user_agent TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ
);
ALTER TABLE auth.sessions OWNER TO boxes_owner;
CREATE INDEX IF NOT EXISTS idx_auth_sessions_user ON auth.sessions(user_id);

CREATE TABLE IF NOT EXISTS auth.oidc_transactions (
    state_hash TEXT PRIMARY KEY,
    nonce_hash TEXT NOT NULL,
    code_verifier TEXT NOT NULL,
    next_path TEXT NOT NULL DEFAULT '/',
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.oidc_transactions OWNER TO boxes_owner;

CREATE TABLE IF NOT EXISTS auth.oauth_clients (
    client_id TEXT PRIMARY KEY,
    client_name TEXT NOT NULL,
    client_secret_hash TEXT NOT NULL DEFAULT '',
    redirect_uris TEXT[] NOT NULL,
    token_endpoint_auth_method TEXT NOT NULL DEFAULT 'none',
    registration_mode TEXT NOT NULL DEFAULT 'dcr' CHECK (registration_mode IN ('dcr', 'cimd', 'static')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'active', 'revoked')),
    approved_by_user_id UUID REFERENCES auth.users(id) ON DELETE SET NULL,
    approved_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.oauth_clients OWNER TO boxes_owner;

CREATE TABLE IF NOT EXISTS auth.oauth_codes (
    code_hash TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES auth.oauth_clients(client_id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    redirect_uri TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    scopes TEXT[] NOT NULL,
    resource TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.oauth_codes OWNER TO boxes_owner;

CREATE TABLE IF NOT EXISTS auth.oauth_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    family_id UUID NOT NULL,
    token_type TEXT NOT NULL CHECK (token_type IN ('access', 'refresh')),
    token_hash TEXT NOT NULL UNIQUE,
    display_prefix TEXT NOT NULL DEFAULT '',
    client_id TEXT NOT NULL REFERENCES auth.oauth_clients(client_id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    scopes TEXT[] NOT NULL,
    resource TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.oauth_tokens OWNER TO boxes_owner;
CREATE INDEX IF NOT EXISTS idx_auth_oauth_tokens_family ON auth.oauth_tokens(family_id);

CREATE TABLE IF NOT EXISTS auth.personal_access_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    display_prefix TEXT NOT NULL,
    scopes TEXT[] NOT NULL,
    expires_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.personal_access_tokens OWNER TO boxes_owner;

CREATE TABLE IF NOT EXISTS auth.audit_log (
    id BIGSERIAL PRIMARY KEY,
    event_type TEXT NOT NULL,
    user_id UUID REFERENCES auth.users(id) ON DELETE SET NULL,
    client_id TEXT NOT NULL DEFAULT '',
    detail JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE auth.audit_log OWNER TO boxes_owner;
CREATE INDEX IF NOT EXISTS idx_auth_audit_created ON auth.audit_log(created_at DESC);

-- Migrate existing allowlisted household users from public.app_user into auth.users.
INSERT INTO auth.users (google_sub, email, display_name, avatar_url, role, active, created_at, updated_at)
SELECT google_sub, lower(trim(email)), display_name, avatar_url, role, is_active, created_at, COALESCE(last_login_at, created_at)
FROM public.app_user
ON CONFLICT (email) DO NOTHING;

-- Track mwap UUID user provenance on domain tables without touching legacy BIGINT columns.
ALTER TABLE public.box ADD COLUMN IF NOT EXISTS auth_user_id UUID REFERENCES auth.users(id) ON DELETE SET NULL;
ALTER TABLE public.disposition_item ADD COLUMN IF NOT EXISTS auth_user_id UUID REFERENCES auth.users(id) ON DELETE SET NULL;
ALTER TABLE public.media_asset ADD COLUMN IF NOT EXISTS auth_user_id UUID REFERENCES auth.users(id) ON DELETE SET NULL;
ALTER TABLE public.upload_ticket ADD COLUMN IF NOT EXISTS auth_user_id UUID REFERENCES auth.users(id) ON DELETE SET NULL;

-- Grant least-privilege permissions across auth and domain tables.
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA auth TO boxes_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA auth TO boxes_app;

GRANT USAGE ON SCHEMA public TO boxes_app, boxes_worker, boxes_explorer, boxes_readonly;
GRANT SELECT, INSERT, UPDATE, DELETE ON
    public.storage_location,
    public.box,
    public.box_item,
    public.disposition_item,
    public.media_asset,
    public.media_keyframe,
    public.location_photo_box_tag,
    public.upload_ticket,
    public.ingest_watermark,
    public.audit_log
TO boxes_app, boxes_worker;

GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO boxes_app, boxes_worker;

GRANT SELECT ON
    public.storage_location,
    public.box,
    public.box_item,
    public.disposition_item,
    public.media_asset,
    public.media_keyframe,
    public.location_photo_box_tag,
    public.ingest_watermark
TO boxes_explorer, boxes_readonly;

REVOKE ALL ON
    public.app_user,
    public.user_session,
    public.oidc_tx,
    public.oauth_client,
    public.oauth_code,
    public.oauth_token,
    public.personal_access_token,
    public.upload_ticket
FROM PUBLIC, boxes_explorer, boxes_readonly;

-- migrate:down
ALTER TABLE public.upload_ticket DROP COLUMN IF EXISTS auth_user_id;
ALTER TABLE public.media_asset DROP COLUMN IF EXISTS auth_user_id;
ALTER TABLE public.disposition_item DROP COLUMN IF EXISTS auth_user_id;
ALTER TABLE public.box DROP COLUMN IF EXISTS auth_user_id;
DROP SCHEMA IF EXISTS core CASCADE;
DROP SCHEMA IF EXISTS platform CASCADE;
DROP SCHEMA IF EXISTS auth CASCADE;
