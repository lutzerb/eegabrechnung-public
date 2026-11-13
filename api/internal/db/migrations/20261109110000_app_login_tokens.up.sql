-- App-Schnittstelle Stufe 1: einmalige Anmeldenachweise für eine Mitglieder-App
-- (QR und Kurzcode aus dem Portal, später Mail-Link und Passwort-Anmeldung).
-- Gespeichert wird nur der SHA-256-Hex des Roh-Tokens bzw. des normalisierten
-- Kurzcodes, nie der Klartext.
--
-- Schema wie in den Migrationen 088, 090 und 091 des GrünLicht-Forks, deshalb
-- durchgehend IF NOT EXISTS: Auf einer Datenbank, die die Tabelle schon hat, ergänzt
-- die Migration nur consumed_at.
CREATE TABLE IF NOT EXISTS app_login_tokens (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash  text        NOT NULL UNIQUE,
    member_id   uuid        NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_app_login_tokens_expires_at ON app_login_tokens (expires_at);

-- Kurzcode (8 Zeichen Crockford-Base32), zeigt auf dieselbe Token-Zeile wie der QR.
ALTER TABLE app_login_tokens ADD COLUMN IF NOT EXISTS code_hash text;
CREATE UNIQUE INDEX IF NOT EXISTS idx_app_login_tokens_code_hash
    ON app_login_tokens (code_hash) WHERE code_hash IS NOT NULL;

-- Herkunft: qr (Portal, QR oder Kurzcode), email (Mail-Link) oder password.
ALTER TABLE app_login_tokens ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'qr';

-- Einmal-Nutzung durch den Kern (erst Stufe 2; in Stufe 1 führt sie das App-Backend).
ALTER TABLE app_login_tokens ADD COLUMN IF NOT EXISTS consumed_at timestamptz;
