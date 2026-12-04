-- Übertragungsweg der EDA-Nachrichten je EEG: 'MAIL' (edanet-E-Mail-Gateway, Standard,
-- bisheriges Verhalten) oder 'PONTON' (PONTON X/P Messenger über den Http Adapter).
-- Ponton ist nötig, sobald das Gateway-Limit (2.500 Nachrichten/Monat) nicht mehr reicht.
ALTER TABLE eegs
    ADD COLUMN IF NOT EXISTS eda_transport text NOT NULL DEFAULT 'MAIL'
        CHECK (eda_transport IN ('MAIL', 'PONTON'));
