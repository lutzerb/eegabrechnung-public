-- Wiederanmeldung per Link nach "Teilnahmefaktor überschritten" (Code 188):
-- Hash des einmaligen Links in der Mail, Zeitpunkt der Einlösung und Versuchszähler.
ALTER TABLE eda_processes
    ADD COLUMN IF NOT EXISTS retry_token_hash text,
    ADD COLUMN IF NOT EXISTS retry_used_at timestamptz,
    ADD COLUMN IF NOT EXISTS retry_attempt int NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX IF NOT EXISTS idx_eda_processes_retry_token
    ON eda_processes (retry_token_hash) WHERE retry_token_hash IS NOT NULL;
