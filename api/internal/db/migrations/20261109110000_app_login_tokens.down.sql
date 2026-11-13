-- Die Up-Migration kann eine bestehende Tabelle aus dem GrünLicht-Fork übernehmen
-- (IF NOT EXISTS). Down entfernt deshalb nur die Spalte, die nur der Kern ergänzt, und
-- lässt Tabelle und Daten stehen; auf einer reinen Kern-Installation kann die leere
-- Tabelle bei Bedarf von Hand gelöscht werden.
ALTER TABLE IF EXISTS app_login_tokens DROP COLUMN IF EXISTS consumed_at;
