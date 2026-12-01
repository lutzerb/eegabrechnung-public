ALTER TABLE eegs
    DROP COLUMN IF EXISTS smtp_auth_mode,
    DROP COLUMN IF EXISTS smtp_oauth_tenant_id,
    DROP COLUMN IF EXISTS smtp_oauth_client_id,
    DROP COLUMN IF EXISTS smtp_oauth_client_secret_enc,
    DROP COLUMN IF EXISTS smtp_oauth_secret_expires_at;
