-- Per-EEG closing line of the member-portal mails (login link, IBAN change, e-mail
-- change). Empty = "Ihr EEG-Team" (previous behaviour).
ALTER TABLE eegs
  ADD COLUMN IF NOT EXISTS mail_signature TEXT NOT NULL DEFAULT '';
