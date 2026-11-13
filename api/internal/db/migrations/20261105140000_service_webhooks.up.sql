-- Service-API: Webhook-Endpunkte und Zustellprotokoll.
CREATE TABLE service_webhooks (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    eeg_id             UUID REFERENCES eegs(id) ON DELETE CASCADE, -- NULL = alle EEGs der Organisation
    url                TEXT NOT NULL,
    events             TEXT[] NOT NULL,
    active             BOOLEAN NOT NULL DEFAULT true,
    secret_enc         TEXT NOT NULL,            -- AES-GCM (CREDENTIAL_ENCRYPTION_KEY)
    prev_secret_enc    TEXT,                     -- altes Secret nach rotate-secret
    prev_secret_until  TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX service_webhooks_org_idx ON service_webhooks (organization_id);

CREATE TABLE service_webhook_deliveries (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    webhook_id       UUID NOT NULL REFERENCES service_webhooks(id) ON DELETE CASCADE,
    event_id         UUID NOT NULL,              -- gleich für alle Endpunkte und alle Wiederholungen
    eeg_id           UUID NOT NULL,
    event            TEXT NOT NULL,
    payload          JSONB NOT NULL,             -- vollständige Hülle (WebhookEvent)
    attempt          INT NOT NULL DEFAULT 0,
    status           TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
    http_status      INT,
    error            TEXT NOT NULL DEFAULT '',
    next_attempt_at  TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at     TIMESTAMPTZ
);
CREATE INDEX service_webhook_deliveries_due_idx ON service_webhook_deliveries (next_attempt_at) WHERE status = 'pending';
CREATE INDEX service_webhook_deliveries_hook_idx ON service_webhook_deliveries (webhook_id, created_at DESC);
