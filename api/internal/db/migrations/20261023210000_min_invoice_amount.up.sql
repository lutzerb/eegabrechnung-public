-- Mindestbetrag je Rechnung. Ein Mitglied wird erst abgerechnet,
-- wenn sein Bruttosaldo seit der letzten Rechnung (Bezug minus Einspeisung, inkl.
-- Gebühren und USt) diesen Betrag erreicht. Die Abrechnung selbst wertet das Feld
-- nicht aus; das Mitgliederportal zeigt damit den bisher offenen Betrag samt Schwelle.
-- 0 = keine Schwelle, die Anzeige im Portal ist dann aus.
-- IF NOT EXISTS: the GrünLicht fork already created this column (its migration 123).
ALTER TABLE eegs ADD COLUMN IF NOT EXISTS min_invoice_amount_eur NUMERIC(10,2) NOT NULL DEFAULT 0;
