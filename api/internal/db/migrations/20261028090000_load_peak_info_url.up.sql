-- Optional link per EEG to a page explaining the load peak. The member portal shows it
-- in the explanation box of the "Lastspitze" tab. Empty = no link (previous behaviour).
ALTER TABLE eegs
  ADD COLUMN IF NOT EXISTS load_peak_info_url TEXT NOT NULL DEFAULT '';
