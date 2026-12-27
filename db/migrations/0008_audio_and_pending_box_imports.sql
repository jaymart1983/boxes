-- migrate:up
-- 0008: Add audio media kind support and pending box assignment payload for unknown-box AI imports.

-- Widen media_asset.media_kind CHECK constraint to allow 'audio'.
DO $$
DECLARE
    con_name TEXT;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE n.nspname = 'public'
          AND t.relname = 'media_asset'
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) LIKE '%media_kind%'
    LOOP
        EXECUTE format('ALTER TABLE public.media_asset DROP CONSTRAINT IF EXISTS %I', con_name);
    END LOOP;
END
$$;

ALTER TABLE public.media_asset
    ADD CONSTRAINT media_asset_media_kind_check
    CHECK (media_kind IN ('photo', 'video', 'audio'));

-- Widen upload_ticket.media_kind CHECK constraint to allow 'audio'.
DO $$
DECLARE
    con_name TEXT;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE n.nspname = 'public'
          AND t.relname = 'upload_ticket'
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) LIKE '%media_kind%'
    LOOP
        EXECUTE format('ALTER TABLE public.upload_ticket DROP CONSTRAINT IF EXISTS %I', con_name);
    END LOOP;
END
$$;

ALTER TABLE public.upload_ticket
    ADD CONSTRAINT upload_ticket_media_kind_check
    CHECK (media_kind IN ('photo', 'video', 'audio'));

-- Widen media_asset.ai_status CHECK constraint to allow 'needs_box_assignment'.
DO $$
DECLARE
    con_name TEXT;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE n.nspname = 'public'
          AND t.relname = 'media_asset'
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) LIKE '%ai_status%'
    LOOP
        EXECUTE format('ALTER TABLE public.media_asset DROP CONSTRAINT IF EXISTS %I', con_name);
    END LOOP;
END
$$;

ALTER TABLE public.media_asset
    ADD CONSTRAINT media_asset_ai_status_check
    CHECK (ai_status IN ('none', 'queued', 'processing', 'done', 'error', 'needs_box_assignment'));

-- Persist AI-extracted items & suggested box metadata while awaiting user box confirmation.
ALTER TABLE public.media_asset
    ADD COLUMN IF NOT EXISTS ai_pending_payload JSONB;

CREATE INDEX IF NOT EXISTS idx_media_needs_box_assignment
    ON public.media_asset (created_at DESC)
    WHERE ai_status = 'needs_box_assignment';

COMMENT ON COLUMN public.media_asset.media_kind IS 'Media asset type: photo, video, or audio.';
COMMENT ON COLUMN public.media_asset.ai_status IS 'AI pipeline state: none, queued, processing, done, error, or needs_box_assignment.';
COMMENT ON COLUMN public.media_asset.ai_pending_payload IS 'Structured AI-extracted items and suggested box metadata awaiting user confirmation (existing vs. new box).';
COMMENT ON COLUMN public.upload_ticket.media_kind IS 'Expected uploaded media asset type: photo, video, or audio.';

-- Preserve 5-role least-privilege grants on public schema tables (zero grants on auth schema).
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON public.media_asset, public.upload_ticket TO boxes_app;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_worker') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON public.media_asset, public.upload_ticket TO boxes_worker;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_explorer') THEN
        GRANT SELECT ON public.media_asset, public.upload_ticket TO boxes_explorer;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'boxes_readonly') THEN
        GRANT SELECT ON public.media_asset, public.upload_ticket TO boxes_readonly;
    END IF;
END
$$;

-- migrate:down
DROP INDEX IF EXISTS public.idx_media_needs_box_assignment;

ALTER TABLE public.media_asset
    DROP COLUMN IF EXISTS ai_pending_payload;

UPDATE public.media_asset
SET ai_status = 'done'
WHERE ai_status = 'needs_box_assignment';

ALTER TABLE public.media_asset
    DROP CONSTRAINT IF EXISTS media_asset_ai_status_check;
ALTER TABLE public.media_asset
    ADD CONSTRAINT media_asset_ai_status_check
    CHECK (ai_status IN ('none', 'queued', 'processing', 'done', 'error'));

DELETE FROM public.upload_ticket WHERE media_kind = 'audio';
ALTER TABLE public.upload_ticket
    DROP CONSTRAINT IF EXISTS upload_ticket_media_kind_check;
ALTER TABLE public.upload_ticket
    ADD CONSTRAINT upload_ticket_media_kind_check
    CHECK (media_kind IN ('photo', 'video'));

DELETE FROM public.media_asset WHERE media_kind = 'audio';
ALTER TABLE public.media_asset
    DROP CONSTRAINT IF EXISTS media_asset_media_kind_check;
ALTER TABLE public.media_asset
    ADD CONSTRAINT media_asset_media_kind_check
    CHECK (media_kind IN ('photo', 'video'));
