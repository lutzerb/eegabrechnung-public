-- Warteschlange für Massenmails (Rechnungen, Kampagnen), die wegen eines
-- vorübergehenden SMTP-Fehlers (z. B. Resend-Rate-Limit/Tageskontingent) nicht
-- zugestellt werden konnten. Ein Hintergrundjob versucht sie später erneut.
CREATE TABLE email_outbox (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    eeg_id          UUID NOT NULL REFERENCES eegs(id) ON DELETE CASCADE,
    email_type      TEXT NOT NULL,
    to_address      TEXT NOT NULL,
    subject         TEXT NOT NULL DEFAULT '',
    member_id       UUID,
    invoice_id      UUID,
    campaign_id     UUID,
    msg             BYTEA,
    status          TEXT NOT NULL DEFAULT 'pending', -- pending | sent | failed
    attempts        INT NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at     TIMESTAMPTZ
);
CREATE INDEX email_outbox_pending_idx ON email_outbox (eeg_id, next_attempt_at) WHERE status = 'pending';
