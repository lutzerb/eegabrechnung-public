-- Der vom Antragsteller eingegebene Empfehlungscode (normalisiert), auch wenn er
-- nicht gewertet wurde (z. B. Feature zwischenzeitlich deaktiviert) — Nachvollziehbarkeit.
ALTER TABLE onboarding_requests ADD COLUMN referral_code_entered TEXT NOT NULL DEFAULT '';
