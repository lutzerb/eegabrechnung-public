-- Nutzungszähler je API-Schlüssel, Tag (Wiener Kalendertag) und EEG – Grundlage der Abrechnung gegenüber dem Partner.
-- Rechnungen werden nicht doppelt gezählt, sondern über service_billing_jobs.api_key_id ausgewertet.
CREATE TABLE api_key_usage_daily (
    api_key_id UUID NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    day        DATE NOT NULL,
    eeg_id     UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000', -- Nil-UUID = Aufruf ohne EEG-Bezug
    requests   BIGINT NOT NULL DEFAULT 0,
    writes     BIGINT NOT NULL DEFAULT 0, -- Anteil der Schreibaufrufe (POST/PUT/PATCH/DELETE)
    errors     BIGINT NOT NULL DEFAULT 0, -- Antworten mit Status >= 400
    PRIMARY KEY (api_key_id, day, eeg_id)
);
