-- Service-API: stabile externe IDs (vom Partnersystem vergeben) für idempotente Upserts.
ALTER TABLE members ADD COLUMN external_id TEXT;
CREATE UNIQUE INDEX members_eeg_external_id_uidx ON members (eeg_id, external_id) WHERE external_id IS NOT NULL;

ALTER TABLE tariff_schedules ADD COLUMN external_id TEXT;
CREATE UNIQUE INDEX tariff_schedules_eeg_external_id_uidx ON tariff_schedules (eeg_id, external_id) WHERE external_id IS NOT NULL;
