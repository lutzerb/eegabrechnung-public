-- Add is_demo flag to eegs table
ALTER TABLE eegs ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;

-- Demo-Daten (Organisation, Benutzer demo@demo.at, Demo-EEG) werden hier bewusst NICHT mehr
-- angelegt: ein Standardzugang mit bekanntem Passwort gehört nicht in jede Installation.
-- Wer eine Demo betreibt, aktiviert das Compose-Profil `demo` (scripts/reset-demo.sql).
