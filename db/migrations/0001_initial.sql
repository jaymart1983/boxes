-- migrate:up
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Users & sessions (Google OIDC federated login)
CREATE TABLE app_user (
    id BIGSERIAL PRIMARY KEY,
    google_sub TEXT UNIQUE,
    email TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at TIMESTAMPTZ
);

CREATE TABLE user_session (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    user_agent TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_user_session_user_id ON user_session(user_id);
CREATE INDEX idx_user_session_expires_at ON user_session(expires_at);

CREATE TABLE oidc_tx (
    state_hash TEXT PRIMARY KEY,
    nonce_hash TEXT NOT NULL,
    code_verifier TEXT NOT NULL,
    next_path TEXT NOT NULL DEFAULT '/',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_oidc_tx_expires_at ON oidc_tx(expires_at);

-- OAuth 2.1 authorization server & Personal Access Tokens for /mcp
CREATE TABLE oauth_client (
    client_id TEXT PRIMARY KEY,
    client_name TEXT NOT NULL,
    client_secret_hash TEXT,
    redirect_uris JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_confidential BOOLEAN NOT NULL DEFAULT TRUE,
    created_by_user_id BIGINT REFERENCES app_user(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ
);

CREATE TABLE oauth_code (
    code_hash TEXT PRIMARY KEY,
    client_id TEXT NOT NULL,
    user_id BIGINT NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    redirect_uri TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    code_challenge_method TEXT NOT NULL DEFAULT 'S256',
    scopes TEXT NOT NULL,
    resource TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ
);
CREATE INDEX idx_oauth_code_expires_at ON oauth_code(expires_at);

CREATE TABLE oauth_token (
    id BIGSERIAL PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    token_type TEXT NOT NULL CHECK (token_type IN ('access', 'refresh')),
    client_id TEXT NOT NULL,
    user_id BIGINT NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    scopes TEXT NOT NULL,
    resource TEXT NOT NULL,
    family_id TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_oauth_token_family_id ON oauth_token(family_id);
CREATE INDEX idx_oauth_token_user_id ON oauth_token(user_id);

CREATE TABLE personal_access_token (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_prefix TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    scopes TEXT NOT NULL DEFAULT 'moving:read moving:write',
    expires_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_pat_user_id ON personal_access_token(user_id);

-- Storage locations (Facility -> Zone/Area hierarchy)
CREATE TABLE storage_location (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    parent_id BIGINT REFERENCES storage_location(id) ON DELETE SET NULL,
    description TEXT NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_storage_location_parent ON storage_location(parent_id);

-- Boxes & pre-printed QR/NFC tags
CREATE TABLE box (
    id BIGSERIAL PRIMARY KEY,
    box_number INTEGER UNIQUE,
    short_code TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL DEFAULT '',
    category_room TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'packing'
        CHECK (status IN ('unassigned', 'packing', 'sealed', 'in_storage', 'moved', 'unpacked')),
    is_fragile BOOLEAN NOT NULL DEFAULT FALSE,
    is_priority BOOLEAN NOT NULL DEFAULT FALSE,
    location_id BIGINT REFERENCES storage_location(id) ON DELETE SET NULL,
    position_hint TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    created_by_user_id BIGINT REFERENCES app_user(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_box_location_id ON box(location_id);
CREATE INDEX idx_box_status ON box(status);
CREATE INDEX idx_box_title_trgm ON box USING gin (title gin_trgm_ops);
CREATE INDEX idx_box_notes_trgm ON box USING gin (notes gin_trgm_ops);
CREATE INDEX idx_box_fts ON box USING gin (
    to_tsvector('english', coalesce(title, '') || ' ' || coalesce(category_room, '') || ' ' || coalesce(position_hint, '') || ' ' || coalesce(notes, ''))
);

-- Structured items inside a box
CREATE TABLE box_item (
    id BIGSERIAL PRIMARY KEY,
    box_id BIGINT NOT NULL REFERENCES box(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    quantity INTEGER NOT NULL DEFAULT 1 CHECK (quantity >= 1),
    color_details TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'ai')),
    confidence DOUBLE PRECISION,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_box_item_box_id ON box_item(box_id);
CREATE INDEX idx_box_item_name_trgm ON box_item USING gin (name gin_trgm_ops);
CREATE INDEX idx_box_item_fts ON box_item USING gin (
    to_tsvector('english', coalesce(name, '') || ' ' || coalesce(color_details, '') || ' ' || coalesce(category, '') || ' ' || coalesce(notes, ''))
);

-- Non-box dispositions (Donated, Sold, Trashed, Loose in Storage, With Us)
CREATE TABLE disposition_item (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    disposition TEXT NOT NULL CHECK (disposition IN ('donated', 'sold', 'trashed', 'loose', 'with_us')),
    location_id BIGINT REFERENCES storage_location(id) ON DELETE SET NULL,
    color_details TEXT NOT NULL DEFAULT '',
    recipient_or_buyer TEXT NOT NULL DEFAULT '',
    price_cents INTEGER,
    notes TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'ai')),
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by_user_id BIGINT REFERENCES app_user(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_disposition_kind ON disposition_item(disposition);
CREATE INDEX idx_disposition_name_trgm ON disposition_item USING gin (name gin_trgm_ops);
CREATE INDEX idx_disposition_fts ON disposition_item USING gin (
    to_tsvector('english', coalesce(name, '') || ' ' || coalesce(color_details, '') || ' ' || coalesce(recipient_or_buyer, '') || ' ' || coalesce(notes, ''))
);

-- Photos & videos attached to boxes, locations, dispositions, or quick inbox
CREATE TABLE media_asset (
    id BIGSERIAL PRIMARY KEY,
    media_kind TEXT NOT NULL CHECK (media_kind IN ('photo', 'video')),
    scope TEXT NOT NULL CHECK (scope IN ('box', 'location', 'disposition', 'inbox')),
    box_id BIGINT REFERENCES box(id) ON DELETE SET NULL,
    location_id BIGINT REFERENCES storage_location(id) ON DELETE SET NULL,
    disposition_id BIGINT REFERENCES disposition_item(id) ON DELETE SET NULL,
    storage_mode TEXT NOT NULL DEFAULT 'local' CHECK (storage_mode IN ('local', 'external_ref')),
    rel_path TEXT,
    medium_path TEXT,
    thumb_path TEXT,
    mime_type TEXT NOT NULL DEFAULT '',
    byte_size BIGINT NOT NULL DEFAULT 0,
    duration_sec DOUBLE PRECISION,
    width INTEGER,
    height INTEGER,
    external_source TEXT,
    external_id TEXT,
    external_url TEXT,
    caption TEXT NOT NULL DEFAULT '',
    transcript TEXT NOT NULL DEFAULT '',
    visual_notes TEXT NOT NULL DEFAULT '',
    captured_at TIMESTAMPTZ,
    uploaded_by_user_id BIGINT REFERENCES app_user(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (external_source, external_id)
);
CREATE INDEX idx_media_scope ON media_asset(scope);
CREATE INDEX idx_media_box_id ON media_asset(box_id);
CREATE INDEX idx_media_location_id ON media_asset(location_id);
CREATE INDEX idx_media_disposition_id ON media_asset(disposition_id);
CREATE INDEX idx_media_fts ON media_asset USING gin (
    to_tsvector('english', coalesce(caption, '') || ' ' || coalesce(transcript, '') || ' ' || coalesce(visual_notes, ''))
);
CREATE INDEX idx_media_visual_trgm ON media_asset USING gin (visual_notes gin_trgm_ops);
CREATE INDEX idx_media_transcript_trgm ON media_asset USING gin (transcript gin_trgm_ops);

-- Extracted keyframes for videos
CREATE TABLE media_keyframe (
    id BIGSERIAL PRIMARY KEY,
    media_id BIGINT NOT NULL REFERENCES media_asset(id) ON DELETE CASCADE,
    frame_index INTEGER NOT NULL,
    timestamp_sec DOUBLE PRECISION NOT NULL,
    rel_path TEXT NOT NULL,
    thumb_path TEXT NOT NULL,
    visual_notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_media_keyframe_media_id ON media_keyframe(media_id);

-- Giant box numbers spotted in wide storage-unit location photos
CREATE TABLE location_photo_box_tag (
    id BIGSERIAL PRIMARY KEY,
    media_id BIGINT NOT NULL REFERENCES media_asset(id) ON DELETE CASCADE,
    box_id BIGINT NOT NULL REFERENCES box(id) ON DELETE CASCADE,
    position_hint TEXT NOT NULL DEFAULT '',
    detected_label TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (media_id, box_id)
);
CREATE INDEX idx_loc_photo_tag_box_id ON location_photo_box_tag(box_id);

-- Single-use pre-signed upload tickets minted via MCP
CREATE TABLE upload_ticket (
    id BIGSERIAL PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    created_by_user_id BIGINT REFERENCES app_user(id) ON DELETE SET NULL,
    target_scope TEXT NOT NULL CHECK (target_scope IN ('box', 'location', 'disposition', 'inbox')),
    box_id BIGINT REFERENCES box(id) ON DELETE SET NULL,
    location_id BIGINT REFERENCES storage_location(id) ON DELETE SET NULL,
    disposition_id BIGINT REFERENCES disposition_item(id) ON DELETE SET NULL,
    media_kind TEXT NOT NULL CHECK (media_kind IN ('photo', 'video')),
    expected_filename TEXT NOT NULL DEFAULT '',
    caption TEXT NOT NULL DEFAULT '',
    transcript TEXT NOT NULL DEFAULT '',
    visual_notes TEXT NOT NULL DEFAULT '',
    external_source TEXT,
    external_id TEXT,
    external_url TEXT,
    max_bytes BIGINT NOT NULL DEFAULT 262144000,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    resulting_media_id BIGINT REFERENCES media_asset(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_upload_ticket_expires_at ON upload_ticket(expires_at);

-- Scheduled ingestion watermarks
CREATE TABLE ingest_watermark (
    source_key TEXT PRIMARY KEY,
    cursor_value TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Lightweight security & MCP audit log
CREATE TABLE audit_log (
    id BIGSERIAL PRIMARY KEY,
    actor_type TEXT NOT NULL,
    actor_id TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    detail JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_audit_log_created_at ON audit_log(created_at DESC);

-- migrate:down
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS ingest_watermark;
DROP TABLE IF EXISTS upload_ticket;
DROP TABLE IF EXISTS location_photo_box_tag;
DROP TABLE IF EXISTS media_keyframe;
DROP TABLE IF EXISTS media_asset;
DROP TABLE IF EXISTS disposition_item;
DROP TABLE IF EXISTS box_item;
DROP TABLE IF EXISTS box;
DROP TABLE IF EXISTS storage_location;
DROP TABLE IF EXISTS personal_access_token;
DROP TABLE IF EXISTS oauth_token;
DROP TABLE IF EXISTS oauth_code;
DROP TABLE IF EXISTS oauth_client;
DROP TABLE IF EXISTS oidc_tx;
DROP TABLE IF EXISTS user_session;
DROP TABLE IF EXISTS app_user;
