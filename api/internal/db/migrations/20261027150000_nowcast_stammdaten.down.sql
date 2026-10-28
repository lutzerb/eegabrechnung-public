ALTER TABLE meter_points DROP CONSTRAINT IF EXISTS meter_points_anlage_chk;
ALTER TABLE meter_points DROP COLUMN IF EXISTS speicher_kwh;
ALTER TABLE meter_points DROP COLUMN IF EXISTS pv_kwp;
ALTER TABLE eegs DROP CONSTRAINT IF EXISTS eegs_wetter_standort_chk;
ALTER TABLE eegs DROP COLUMN IF EXISTS wetter_lon;
ALTER TABLE eegs DROP COLUMN IF EXISTS wetter_lat;
