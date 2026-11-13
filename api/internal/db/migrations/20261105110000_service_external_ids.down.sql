DROP INDEX IF EXISTS tariff_schedules_eeg_external_id_uidx;
ALTER TABLE tariff_schedules DROP COLUMN IF EXISTS external_id;
DROP INDEX IF EXISTS members_eeg_external_id_uidx;
ALTER TABLE members DROP COLUMN IF EXISTS external_id;
