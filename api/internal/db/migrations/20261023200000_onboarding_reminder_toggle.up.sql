-- Per-EEG switch for the hourly 72h onboarding reminders (eda_sent requests and
-- abandoned email verifications). Default true = previous behaviour.
-- IF NOT EXISTS: the GrünLicht fork already created this column (its migration 087).
ALTER TABLE eegs
  ADD COLUMN IF NOT EXISTS onboarding_reminder_enabled BOOLEAN NOT NULL DEFAULT true;
