-- migrate:up
ALTER TABLE media_asset
    ADD COLUMN IF NOT EXISTS ai_status TEXT NOT NULL DEFAULT 'none'
        CHECK (ai_status IN ('none', 'queued', 'processing', 'done', 'error')),
    ADD COLUMN IF NOT EXISTS ai_summary TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ai_error TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ai_analyzed_at TIMESTAMPTZ;

-- migrate:down
ALTER TABLE media_asset
    DROP COLUMN IF EXISTS ai_analyzed_at,
    DROP COLUMN IF EXISTS ai_error,
    DROP COLUMN IF EXISTS ai_summary,
    DROP COLUMN IF EXISTS ai_status;
