-- Now-Cast-Stammdaten (Datenvertrag mit einem Now-Cast-Dienst, Teil 1).
--
-- Wetterstandort der EEG: auf zwei Nachkommastellen gerundet (etwa 1 km), also
-- Gemeindeebene und ausdrücklich NICHT die Adresse eines Mitglieds. Beide Werte
-- gesetzt oder beide leer.
ALTER TABLE eegs
  ADD COLUMN IF NOT EXISTS wetter_lat DOUBLE PRECISION,
  ADD COLUMN IF NOT EXISTS wetter_lon DOUBLE PRECISION;
ALTER TABLE eegs
  ADD CONSTRAINT eegs_wetter_standort_chk CHECK (
    (wetter_lat IS NULL AND wetter_lon IS NULL)
    OR (wetter_lat IS NOT NULL AND wetter_lon IS NOT NULL
        AND wetter_lat BETWEEN -90 AND 90 AND wetter_lon BETWEEN -180 AND 180)
  );

-- Anlagendaten je Zählpunkt: installierte PV-Leistung (kWp) und nutzbare
-- Speicherkapazität (kWh). NULL = unbekannt, 0 = keine. Die Leistung der EEG je
-- Tag ergibt sich zusammen mit meter_point_registration_periods.
ALTER TABLE meter_points
  ADD COLUMN IF NOT EXISTS pv_kwp NUMERIC(10,2),
  ADD COLUMN IF NOT EXISTS speicher_kwh NUMERIC(10,2);
ALTER TABLE meter_points
  ADD CONSTRAINT meter_points_anlage_chk CHECK (
    (pv_kwp IS NULL OR pv_kwp >= 0) AND (speicher_kwh IS NULL OR speicher_kwh >= 0)
  );
