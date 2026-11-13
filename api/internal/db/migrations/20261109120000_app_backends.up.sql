-- App-Schnittstelle Stufe 1: angebundene App-Backends je Organisation (z. B. ein
-- Dienst, der die Geräte-Sessions einer Mitglieder-App hält). Das Backend meldet sich
-- mit einem API-Schlüssel an; gespeichert wird nur dessen SHA-256-Hex. Erreichbar sind
-- nur Mitglieder der eigenen Organisation. Ein widerrufenes Backend gilt sofort nicht mehr.
CREATE TABLE IF NOT EXISTS app_backends (
    id                 uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name               text        NOT NULL,
    api_key_hash       text        NOT NULL UNIQUE,
    -- Basis für Rückrufe (Bestätigung, Geräteliste); Schlüssel dafür verschlüsselt
    -- mit CREDENTIAL_ENCRYPTION_KEY, leer = noch keiner hinterlegt
    callback_base_url  text        NOT NULL DEFAULT '',
    callback_token_enc text        NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    revoked_at         timestamptz
);

CREATE INDEX IF NOT EXISTS app_backends_org_idx ON app_backends (organization_id) WHERE revoked_at IS NULL;
