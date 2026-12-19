-- migrate:up
ALTER TABLE oauth_client
    ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS registration_source TEXT NOT NULL DEFAULT 'manual',
    ADD COLUMN IF NOT EXISTS token_endpoint_auth_method TEXT NOT NULL DEFAULT 'client_secret_post';

UPDATE oauth_client SET approved_at = created_at WHERE approved_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_oauth_client_pending
    ON oauth_client(created_at)
    WHERE approved_at IS NULL AND revoked_at IS NULL;

-- migrate:down
DROP INDEX IF EXISTS idx_oauth_client_pending;
ALTER TABLE oauth_client
    DROP COLUMN IF EXISTS token_endpoint_auth_method,
    DROP COLUMN IF EXISTS registration_source,
    DROP COLUMN IF EXISTS approved_at;
