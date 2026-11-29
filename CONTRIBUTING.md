# Mitwirken

Danke, dass du zu `eegabrechnung` beitragen möchtest! Pull Requests sind willkommen — bitte lies vorher kurz, wie sie hier ablaufen, weil das öffentliche Repository eine Besonderheit hat.

## Das öffentliche Repository ist ein Spiegel

Entwickelt wird in einem privaten Hauptrepository. Dieses Repository (`eegabrechnung-public`) wird daraus als **Release-Commit** gespiegelt; Änderungen, die direkt hier gemergt würden, würden beim nächsten Spiegeln überschrieben. Deshalb gilt:

- **Pull Requests werden hier nicht über den GitHub-„Merge“-Knopf übernommen.** Sie werden geprüft, in das Hauptrepository übernommen und kommen mit dem nächsten Release hierher zurück.
- **Deine Autorenschaft bleibt erhalten:** Wir übernehmen deine Commits mit dir als Autor/Autorin.
- Dein PR wird danach mit einem Kommentar geschlossen („über das Hauptrepository übernommen“). Das ist Teil des Verfahrens und kein Zeichen von Ablehnung. Wird ein PR nicht übernommen, schreiben wir dir den Grund.

## Was einen PR leicht übernehmbar macht

- **Ein Thema pro PR.** Kleine, fokussierte PRs sind schnell geprüft; große (viele Dateien, Migration, Abrechnung/SEPA) brauchen mehr Zeit.
- **Beschreibung mit Motivation:** welches Problem, welche Änderung, was bewusst nicht enthalten ist.
- **Tests:** `cd api && go vet ./... && go test ./...` und `cd web && npx tsc --noEmit` sollten grün sein. Neue Logik bitte mit Test.
- **Datenbank-Migrationen** mit Zeitstempel statt Nummer: `YYYYMMDDHHMMSS_name.up.sql` + `.down.sql`; `scripts/check-migrations.sh` muss grün sein. Migrationen additiv und wiederholbar schreiben (`IF NOT EXISTS`).
- **Mandantentrennung:** Jeder Handler mit `{eegID}` muss Zugriff auf die Organisation und die Zugehörigkeit des Objekts zur EEG prüfen. Öffentliche Portal-Routen dürfen nur Daten des eigenen Mitglieds berühren.
- **Keine echten Daten:** keine Namen, Adressen, IBANs, Zählpunkte, Zugangsdaten oder Kundenbezeichnungen in Code, Tests, Fixtures oder Beschreibung.
- **Dokumentation:** neue Funktionen kurz in `CLAUDE.md` (Feature-Liste bzw. Migrationstabelle) festhalten; neue Service-API-Endpunkte und -Felder gehören in `api/docs/service-api.openapi.yaml`.
- Sprache: Code und Kommentare dürfen Deutsch oder Englisch sein, Oberfläche und Fachbegriffe sind Deutsch (österreichisches Energierecht).

## Sicherheitslücken

Bitte **nicht** als öffentliches Issue oder PR melden, siehe [SECURITY.md](SECURITY.md).

## Support

Das Projekt wird auf `best effort`-Basis gepflegt, ohne garantierte Reaktionszeiten.
