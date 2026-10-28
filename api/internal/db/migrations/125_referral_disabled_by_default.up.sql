ALTER TABLE eegs ALTER COLUMN referral_enabled SET DEFAULT false;
UPDATE eegs SET referral_enabled = false;
