-- OAuth 2.0 (XOAUTH2) für den Rechnungs-SMTP: Microsoft 365 mit Client-Credentials.
-- Jede EEG trägt die Daten ihrer eigenen App-Registrierung ein (kein zentraler App-Account).
-- smtp_auth_mode: 'password' (Standard, bisheriges Verhalten) | 'microsoft_oauth'.
-- Das Client-Secret liegt wie die SMTP-Passwörter mit CREDENTIAL_ENCRYPTION_KEY verschlüsselt.
ALTER TABLE eegs
    ADD COLUMN IF NOT EXISTS smtp_auth_mode text NOT NULL DEFAULT 'password',
    ADD COLUMN IF NOT EXISTS smtp_oauth_tenant_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS smtp_oauth_client_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS smtp_oauth_client_secret_enc text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS smtp_oauth_secret_expires_at date;
