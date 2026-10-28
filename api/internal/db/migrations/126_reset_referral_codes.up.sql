-- Alte 16-stellige Hex-Codes verwerfen; neue (kurze) Codes werden beim nächsten Abruf erzeugt.
UPDATE members SET referral_code = NULL WHERE referral_code ~ '^[0-9a-f]{16}$';
