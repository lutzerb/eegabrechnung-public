-- Now-Cast-Freigabe (Datenvertrag mit einem Now-Cast-Dienst, Teil 2).
--
-- Jede Annahme eines Texts (Freigabe oder AV-Vertrag) ist eine Zeile. Sie wird nie
-- geändert, außer dass sie beim Widerruf oder bei der Annahme einer neuen Fassung
-- ein Ende bekommt. So bleibt nachvollziehbar, wer wann welche Fassung angenommen
-- hat (Art. 28 Abs. 9 DSGVO: elektronische Form, Nachweis der Annahme).
CREATE TABLE IF NOT EXISTS nowcast_freigaben (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    eeg_id             uuid NOT NULL REFERENCES eegs(id) ON DELETE CASCADE,
    art                text NOT NULL CHECK (art IN ('freigabe', 'avv')),
    fassung            text NOT NULL,
    pruefsumme         text NOT NULL,
    eeg_bezeichnung    text NOT NULL,
    angenommen_von     uuid REFERENCES users(id) ON DELETE SET NULL,
    angenommen_name    text NOT NULL,
    angenommen_funktion text NOT NULL,
    angenommen_am      timestamptz NOT NULL DEFAULT now(),
    ende_am            timestamptz,
    ende_grund         text CHECK (ende_grund IN ('widerruf', 'neue_fassung')),
    ende_von           uuid REFERENCES users(id) ON DELETE SET NULL,
    ende_name          text,
    CHECK ((ende_am IS NULL) = (ende_grund IS NULL))
);

-- Je EEG und Art höchstens eine laufende Annahme.
CREATE UNIQUE INDEX IF NOT EXISTS nowcast_freigaben_aktiv_idx
    ON nowcast_freigaben (eeg_id, art) WHERE ende_am IS NULL;
CREATE INDEX IF NOT EXISTS nowcast_freigaben_eeg_idx
    ON nowcast_freigaben (eeg_id, angenommen_am DESC);
