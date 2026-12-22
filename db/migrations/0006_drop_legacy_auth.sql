-- migrate:up
-- Remove legacy pre-mwap auth/OAuth/PAT tables and BIGINT user FK columns.
-- All authentication, sessions, OAuth 2.1, PATs, and audit logs live in schema auth.

ALTER TABLE public.box DROP COLUMN IF EXISTS created_by_user_id;
ALTER TABLE public.disposition_item DROP COLUMN IF EXISTS created_by_user_id;
ALTER TABLE public.media_asset DROP COLUMN IF EXISTS uploaded_by_user_id;
ALTER TABLE public.upload_ticket DROP COLUMN IF EXISTS created_by_user_id;

DROP TABLE IF EXISTS public.audit_log;
DROP TABLE IF EXISTS public.personal_access_token;
DROP TABLE IF EXISTS public.oauth_token;
DROP TABLE IF EXISTS public.oauth_code;
DROP TABLE IF EXISTS public.oauth_client;
DROP TABLE IF EXISTS public.oidc_tx;
DROP TABLE IF EXISTS public.user_session;
DROP TABLE IF EXISTS public.app_user;

-- migrate:down
-- Irreversible legacy cleanup (fail forward).
SELECT 1;
