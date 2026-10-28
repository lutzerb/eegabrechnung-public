-- Per-EEG switch for the "Lastspitze" tab in the member portal (monthly peak
-- quarter-hour load per consumption meter point, relevant for the power-based grid
-- tariff from 2027). Default false = previous behaviour.
ALTER TABLE eegs
  ADD COLUMN IF NOT EXISTS load_peak_portal_enabled BOOLEAN NOT NULL DEFAULT FALSE;
