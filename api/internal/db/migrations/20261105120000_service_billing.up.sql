-- Rechnungspositionen: bisher nur im PDF, jetzt strukturiert gespeichert (Service-API, Auswertungen).
-- Altrechnungen haben keine Positionen (kein Backfill).
CREATE TABLE invoice_lines (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id  UUID NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
    pos         INT NOT NULL,
    kind        TEXT NOT NULL, -- energy_consumption | energy_generation | fixed_fee | participation_fee | meter_point_fee | extra_meter | service_fee_consumption | service_fee_generation | referral_bonus
    side        TEXT NOT NULL, -- consumption | generation | other
    description TEXT NOT NULL,
    quantity    NUMERIC,       -- kWh, Monate oder Anzahl
    unit        TEXT NOT NULL DEFAULT '',
    unit_price  NUMERIC,       -- ct/kWh bzw. EUR je Einheit (siehe unit_price_unit)
    unit_price_unit TEXT NOT NULL DEFAULT '',
    net_amount  NUMERIC NOT NULL, -- Gutschrift-Positionen negativ; Summe aller Zeilen = invoices.net_amount
    vat_pct     NUMERIC NOT NULL DEFAULT 0,
    vat_amount  NUMERIC NOT NULL DEFAULT 0,
    period_from DATE,
    period_to   DATE,
    meta        JSONB NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (invoice_id, pos)
);

-- Abrechnungsaufträge der Service-API. Der Lauf selbst (billing_runs) entsteht erst bei der Ausführung;
-- der Auftrag trägt Status, Parameter und Fehler (queued → running → draft/failed).
CREATE TABLE service_billing_jobs (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    eeg_id          UUID NOT NULL REFERENCES eegs(id) ON DELETE CASCADE,
    api_key_id      UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    status          TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
    period_start    TIMESTAMPTZ NOT NULL,
    period_end      TIMESTAMPTZ NOT NULL,
    billing_type    TEXT NOT NULL DEFAULT 'all',
    member_ids      UUID[],
    force           BOOLEAN NOT NULL DEFAULT false,
    auto_finalize   BOOLEAN NOT NULL DEFAULT false,
    send_invoices   BOOLEAN NOT NULL DEFAULT false,
    sync_checksum   TEXT,
    billing_run_id  UUID REFERENCES billing_runs(id) ON DELETE SET NULL,
    error           JSONB,
    result          JSONB NOT NULL DEFAULT '{}'::jsonb, -- Warnungen, Versandergebnis
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ
);
CREATE INDEX service_billing_jobs_eeg_idx ON service_billing_jobs (eeg_id, created_at DESC);
CREATE INDEX service_billing_jobs_queue_idx ON service_billing_jobs (created_at) WHERE status = 'queued';
CREATE UNIQUE INDEX service_billing_jobs_run_uidx ON service_billing_jobs (billing_run_id) WHERE billing_run_id IS NOT NULL;
