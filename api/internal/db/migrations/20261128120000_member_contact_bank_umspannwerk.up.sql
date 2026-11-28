-- Zusätzliche, rein informative Stammdatenfelder (keine Auswirkung auf Abrechnung/EDA):
--   members.titel        akademischer Titel / Anrede-Zusatz (z. B. "DI (FH)", "Mag.")
--   members.telefon      Telefonnummer (wird beim Onboarding bereits erfasst, landet jetzt auch am Mitglied)
--   members.kontoinhaber abweichender Kontoinhaber der IBAN; leer = Name des Mitglieds.
--                        Wird als Debtor-Name in pain.008 und im SEPA-Mandat verwendet.
--   members.bankname     Name der Bank (informativ)
--   meter_points.umspannwerk  Umspannwerk des Zählpunkts (z. B. für lokale/regionale Zuordnung)
--   meter_points.anlagenname  Name des Zählpunkts/der Anlage (Rechnungen, Berichte)
ALTER TABLE members      ADD COLUMN IF NOT EXISTS titel        text NOT NULL DEFAULT '';
ALTER TABLE members      ADD COLUMN IF NOT EXISTS telefon      text NOT NULL DEFAULT '';
ALTER TABLE members      ADD COLUMN IF NOT EXISTS kontoinhaber text NOT NULL DEFAULT '';
ALTER TABLE members      ADD COLUMN IF NOT EXISTS bankname     text NOT NULL DEFAULT '';
ALTER TABLE meter_points ADD COLUMN IF NOT EXISTS umspannwerk  text NOT NULL DEFAULT '';
-- Anlagenname: vom Mitglied vergebener Name des Zählpunkts (z. B. "PV Dach Süd"),
-- wird auf Rechnungen und in Berichten neben dem Zählpunkt angedruckt.
ALTER TABLE meter_points ADD COLUMN IF NOT EXISTS anlagenname  text NOT NULL DEFAULT '';

-- Herkunft des SEPA-Mandatsnachweises: '' = online (Onboarding, Portal, Service-API),
-- 'manuell' = Mandatsdatum von der Verwaltung erfasst (z. B. Papiermandat, Übernahme aus Altsystem).
ALTER TABLE members      ADD COLUMN IF NOT EXISTS sepa_mandate_quelle text NOT NULL DEFAULT '';

-- Telefonnummern aus bereits umgewandelten Onboarding-Anträgen nachtragen.
UPDATE members m
   SET telefon = o.phone
  FROM onboarding_requests o
 WHERE o.converted_member_id = m.id
   AND m.telefon = ''
   AND o.phone <> '';
