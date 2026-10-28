-- Optional override of the ECType/ShareType declared to the Netzbetreiber. Empty =
-- derived from gemeinschaft_typ (domain.ShareTypeFor: EEG RC_R, GEA GC, BEG CC).
-- Only EEGs may set RC_R or RC_L (regional/local).
ALTER TABLE eegs
  ADD COLUMN IF NOT EXISTS eda_share_type TEXT NOT NULL DEFAULT '';
