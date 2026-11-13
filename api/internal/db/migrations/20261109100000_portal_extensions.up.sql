-- Portal-Erweiterungen: zusätzliche Tabs im Mitgliederportal, die eine externe Seite
-- einbetten. Der Kern kennt nur Titel, Adresse, Freigabe und Reihenfolge; die Seite
-- erhält per postMessage ein kurzlebiges, mit dem Schlüssel der Erweiterung
-- signiertes Mitglieds-Token. Ohne Zeile in dieser Tabelle zeigt das Portal nichts.
CREATE TABLE IF NOT EXISTS portal_extensions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    eeg_id         uuid NOT NULL REFERENCES eegs(id) ON DELETE CASCADE,
    title          text NOT NULL,
    url            text NOT NULL,
    -- Signaturschlüssel (HS256), AES-256-GCM mit CREDENTIAL_ENCRYPTION_KEY
    secret_enc     text NOT NULL,
    -- NULL = alle Mitglieder der EEG, sonst nur diese Mitgliedsnummern
    member_numbers text[],
    sort_order     integer NOT NULL DEFAULT 0,
    enabled        boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS portal_extensions_eeg_idx
    ON portal_extensions (eeg_id, sort_order, created_at);
