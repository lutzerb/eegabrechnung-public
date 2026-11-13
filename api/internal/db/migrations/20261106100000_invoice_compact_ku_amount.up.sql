-- Individuelles Rechnungsdesign: bei Kleinunternehmer-EEGs (keine USt) statt
-- "Nettobetrag Bezug / USt. 0 % / Bruttobetrag Bezug" nur eine Zeile "Betrag Bezug".
ALTER TABLE eegs ADD COLUMN invoice_compact_ku_amount boolean NOT NULL DEFAULT false;
