-- Service-API: API-Schlüssel, Idempotenz-Speicher, Audit-Log.

CREATE TABLE api_keys (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    eeg_id             UUID REFERENCES eegs(id) ON DELETE CASCADE, -- NULL = alle EEGs der Organisation
    name               TEXT NOT NULL,
    key_prefix         TEXT NOT NULL,        -- erste Zeichen des Klartexts, nur zur Anzeige
    key_hash           TEXT NOT NULL UNIQUE, -- SHA-256 (hex) des Klartext-Schlüssels
    scopes             TEXT[] NOT NULL DEFAULT '{}',
    rate_limit_per_min INT NOT NULL DEFAULT 600 CHECK (rate_limit_per_min > 0),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at       TIMESTAMPTZ,
    expires_at         TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ
);
CREATE INDEX api_keys_org_idx ON api_keys (organization_id);

-- Wiederholte Aufrufe mit demselben Idempotency-Key liefern die gespeicherte Antwort.
CREATE TABLE idempotency_keys (
    api_key_id    UUID NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    idem_key      TEXT NOT NULL,
    request_hash  TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'in_progress' CHECK (status IN ('in_progress', 'completed')),
    response_code INT,
    response_type TEXT,
    response_body BYTEA,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (api_key_id, idem_key)
);
CREATE INDEX idempotency_keys_created_idx ON idempotency_keys (created_at);

-- Schreibzugriffe über die Service-API (wer, was, wann, mit welchem Ergebnis).
CREATE TABLE service_audit_log (
    id              BIGSERIAL PRIMARY KEY,
    api_key_id      UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    organization_id UUID,
    eeg_id          UUID,
    method          TEXT NOT NULL,
    path            TEXT NOT NULL,
    status          INT NOT NULL,
    request_id      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX service_audit_log_org_idx ON service_audit_log (organization_id, created_at DESC);
