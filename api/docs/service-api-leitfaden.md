# Service-API – Integrationsleitfaden (Beta)

Stand: November 2026 · Begleitdokument: `service-api.openapi.yaml` (OpenAPI 3.1, in Swagger/Postman/Insomnia ladbar)

Diese Schnittstelle bindet ein Fremdsystem an die EEG-Abrechnung an: Das Partnersystem liefert Stammdaten und 15-Minuten-Messwerte, wir berechnen die Abrechnung, erzeugen Rechnungen und Gutschriften als PDF, versenden sie per E-Mail und stellen SEPA-Dateien bereit. Der Leitfaden beschreibt den Ablauf und die wichtigsten Regeln; das genaue Format jedes Endpunkts steht in der YAML-Datei.

## 1. Zugang

| | |
|---|---|
| Basis-URL | `https://api.eegwn.at/api/v1/service` |
| Authentifizierung | Header `X-API-Key: sk_test_…` (Testbetrieb) bzw. `sk_live_…` |
| Verbindungstest | `GET /ping` – liefert Name, Rechte (Scopes) und zugängliche Gemeinschaften des Schlüssels |
| Transport | nur HTTPS |

```
curl -H "X-API-Key: $KEY" https://api.eegwn.at/api/v1/service/ping
```

Ein Schlüssel gehört zu einer Organisation und ist optional auf genau eine Gemeinschaft (EEG/GEA/BEG) beschränkt. Fremde Gemeinschaften und fremde IDs liefern immer `404`. Rechte werden über Scopes vergeben: `master:read`, `master:write`, `readings:read`, `readings:write`, `billing:run`, `billing:read`, `invoices:send`, `payments:write`, `sepa:read`, `webhooks:manage`.

## 2. Konventionen

* **Format:** JSON (UTF-8). Unbekannte Felder werden mit `422` abgelehnt, damit Tippfehler sofort auffallen.
* **Energie:** immer **kWh** als Dezimalzahl mit Punkt.
* **Geld:** EUR; Preise in ct/kWh netto. Beträge werden je Position auf 2 Nachkommastellen gerundet.
* **Zeit:** Zeitpunkte als ISO-8601 mit Offset oder `Z`. Kalendertage (z. B. `period_start`) gelten in `Europe/Vienna`; `period_end` ist **inklusive**.
* **IDs:** Eigene Objekte (Mitglieder, Tarifpläne) werden über eine vom Partner vergebene `external_id` angesprochen (max. 100 Zeichen, je Gemeinschaft eindeutig). Von uns erzeugte Objekte (Lauf, Rechnung) haben eine UUID.
* **Idempotenz:** `POST` akzeptiert `Idempotency-Key`. Eine Wiederholung innerhalb von 24 h liefert die gespeicherte Antwort (`409`, wenn derselbe Key noch läuft, `422` bei anderem Inhalt). `PUT` ist ohnehin idempotent.
* **Paginierung:** `limit` (max. 500) und `cursor`; die Antwort enthält `next_cursor`.
* **Fehler:** `application/problem+json` mit `code`, `title`, `status`, `detail`, `request_id` und bei Validierungsfehlern `errors[]` je Feld. Bitte `request_id` bei Rückfragen angeben.
* **Limits:** Body max. 8 MB; Messwerte max. 20 000 je Aufruf; Mitglieder-Bulk max. 500; Rate-Limit 600 Anfragen/Minute je Schlüssel (`429` mit `Retry-After`).

## 3. Ablauf

1. **Konfiguration** der Gemeinschaft: `GET/PATCH /eegs/{eegId}` (Rechnungssteller, Preise, USt, Gebühren, Nummernkreise, SEPA, Texte). Echtes PATCH: nicht genannte Felder bleiben unverändert, `null` gilt als „unverändert“. SMTP- und EDA-Zugangsdaten sind nicht änderbar. Nummernkreise sind nach der ersten Rechnung gesperrt (nur der Startwert kann erhöht werden).
2. **Stammdaten:** `PUT /eegs/{eegId}/members/{externalId}` (Mitglied inkl. Zählpunkte und SEPA-Mandatsnachweis), `PUT …/members` als Bulk (`dry_run`, `prune`), `PUT …/tariff-plans/{externalId}`, `PUT …/members/{externalId}/individual-tariff`. `GET …/sync-state` liefert Zähler und eine Gesamtprüfsumme.
3. **Messwerte:** `POST /eegs/{eegId}/readings`, laufend. Prüfung mit `GET …/readings/coverage`.
4. **Abrechnung:** Das Partnersystem löst jeden Lauf selbst aus (z. B. monatlich oder quartalsweise, kurz nach der Datenübertragung); einen automatischen Zeitplan auf unserer Seite gibt es nicht. `POST …/billing-runs` (asynchron, `202`) → Status `queued` → `running` → `draft`/`failed`.
5. **Freigabe:** `POST …/billing-runs/{runId}/finalize` (oder `auto_finalize` im Start-Request).
6. **Versand:** `POST …/billing-runs/{runId}/send` (oder `send_invoices` im Start-Request).
7. **Ergebnisse:** Rechnungsliste, PDF, ZIP, XLSX, SEPA-Dateien.
8. **Zahlungen:** Zahlungseingang, Rücklastschrift oder Kontoauszug melden.

## 4. Stammdaten im Detail

* Mitglieder werden per Upsert angelegt oder aktualisiert. Fehlende Felder bleiben unverändert (beim Anlegen gelten Standardwerte). `iban` wird geprüft (Prüfsumme). Eine Mitgliedsnummer wird vergeben, wenn keine übergeben wird; sie dient als SEPA-Mandatsreferenz.
* Zählpunkte hängen am Mitglied: `zaehlpunkt`, `energierichtung` (`CONSUMPTION`/`GENERATION`), `registriert_seit`, optional `abgemeldet_am`. Wechselt ein Zählpunkt das Mitglied (Mieterwechsel), wird der alte Zählpunkt abgemeldet und für das neue Mitglied neu angelegt; die Historie bleibt erhalten.
* Tarifpläne: zeitlich gestaffelte Preise (Jahr/Monat/Tag/15 Minuten). Zeitgrenzen werden auf Wiener Kalendertage ausgerichtet; Überlappungen werden abgelehnt. Der Standardtarif trägt keine Gebühren-Overrides. Mitglieder können einem Plan zugewiesen werden (`tarifplan_external_id`); ein Individualtarif geht vor. Preise gelten je Mitglied (getrennt nach Bezug und Einspeisung) und für alle Zählpunkte des Mitglieds gleich; ein Individualtarif hat Gültigkeitszeiträume (Start-/Enddatum je Preisabschnitt).
* Mitglieder, die der Partner nicht mehr führt, werden nicht gelöscht, solange offene Rechnungen existieren (`409`).
* Teilnahmefaktoren (Mehrfachteilnahme) lesen: `GET /eegs/{eegId}/participations` (Scope `master:read`), optional `zaehlpunkt` und `stichtag`. Je Zählpunkt der Faktor an dieser Gemeinschaft mit `gueltig_ab`/`gueltig_bis`; für Zeiträume der Registrierung ohne erfassten Eintrag `100` mit `quelle: standard` (Annahme; nie angemeldete Zählpunkte fehlen). Beim Bezug enthalten die Messwerte den vollen Messwert, der gewichtete Verbrauch ist Faktor × Messwert.

## 5. Messwerte

Jeder Wert gilt für ein 15-Minuten-Intervall (`zeitpunkt` = Beginn, auf :00/:15/:30/:45 ausgerichtet, mit Offset). Die Felder hängen von der Richtung des Zählpunkts ab:

| Richtung | Pflicht | Optional | Nicht erlaubt |
|---|---|---|---|
| Bezug (`CONSUMPTION`) | `eigendeckung_kwh` | `gesamt_kwh`, `gemeinschaft_kwh` | `reststrom_kwh` |
| Einspeisung (`GENERATION`) | `gemeinschaft_kwh` | `gesamt_kwh`, `reststrom_kwh` | `eigendeckung_kwh` |

`eigendeckung_kwh` (Bezug) bzw. `gemeinschaft_kwh` (Einspeisung) sind die abrechnungsrelevanten Werte. Liefert das Partnersystem nur die gemeinschaftsbezogenen Werte, genügt das: `gesamt_kwh` ist optional und wird sonst mit dem abrechnungsrelevanten Wert gleichgesetzt (Netzbezug bzw. Resteinspeisung auf der Rechnung sind dann 0). `qualitaet` ist `L0`–`L3` (Standard `L0`); `L3` wird nicht abgerechnet.

Der Upsert ist je Zählpunkt und Zeitpunkt atomar pro Aufruf. Nichts wird still verworfen: Die Antwort zählt abgewiesene Werte nach Grund (`unknown_zaehlpunkt`, `before_registration`, `after_deregistration`, `invalid_timestamp`, `invalid_value`, `duplicate`) und nennt Beispiele. Mit `dry_run` wird nur geprüft. Die Vollständigkeitsprüfung kennt Zeitumstellungstage (92 bzw. 100 Intervalle).

## 6. Abrechnungslauf

```
POST /eegs/{eegId}/billing-runs
{ "period_start": "2026-10-01", "period_end": "2026-10-31",
  "billing_type": "all", "auto_finalize": false, "send_invoices": false }
```

* Vorab-Prüfungen: Überschneidung mit einem bestehenden Lauf (`409 overlap`, `existing_run_id`), Datenlücken (`409 data_gaps` mit Details, übersteuerbar mit `force`), keine Messwerte (`422`), veraltete Stammdaten (`409 stale_master_data`, wenn `require_sync_checksum` nicht zur aktuellen Prüfsumme passt).
* `"preview": true` rechnet nur die Beträge, ohne PDFs und ohne Speicherung, und antwortet sofort.
* Pro Gemeinschaft läuft höchstens ein Lauf gleichzeitig. Der Status steht unter `GET …/billing-runs/{runId}` (`queued`, `running`, `draft`, `finalized`, `failed`).
* Ein `draft` kann verworfen werden (`DELETE`). Ein finalisierter Lauf wird über `…/cancel` storniert; dabei entstehen Storno-PDFs.
* Rechnungen enthalten strukturierte Positionen (Bezug, Einspeisung, Gebühren, Servicegebühr, Freikontingent, Rabatt) mit Netto/USt je Zeile; die Summe der Positionen entspricht dem Nettobetrag. Gutschriften sind negativ. Rechnungen, die vor Einführung der API entstanden, haben keine Positionen.

## 7. Ergebnisse, Versand, Zahlungen

* `GET …/billing-runs/{runId}/invoices`, `GET /eegs/{eegId}/invoices` (Filter, paginiert), `…/invoices/{id}`, `…/invoices/{id}/pdf`, `…/documents.zip`, `…/export.xlsx`.
* **SEPA** nur für finalisierte Läufe: `…/sepa/direct-debit` (pain.008) und `…/sepa/credit-transfer` (pain.001). Rechnungen ohne gültige IBAN/Mandat werden übersprungen; die Anzahl steht im Header `X-Skipped-Count`.
* **Versand:** Wir versenden über den bei uns hinterlegten SMTP-Zugang der Gemeinschaft (`…/send`, `…/invoices/{id}/resend`). Der Versand ist asynchron; Ergebnis per Webhook oder Abfrage des Laufs. In Demo-Gemeinschaften wird nicht versendet.
* **Zahlungen:** `PUT …/invoices/{id}/payment` (`paid: true` mit `paid_at`, zurücknehmen mit `paid: false`), `PUT`/`DELETE …/invoices/{id}/sepa-return` (Rücklastschrift melden bzw. zurücknehmen), `POST …/payments/camt053` (Kontoauszug, ordnet über die End-to-End-ID zu), `POST …/payments/camt054` (Rücklastschriften).

## 8. Webhooks

`POST /webhooks` mit `url` (nur `https`), `events` und optional `eeg_id`. Das Secret wird nur bei Anlage und `rotate-secret` ausgegeben.

Ereignisse: `billing_run.queued`, `billing_run.completed`, `billing_run.finalized`, `billing_run.failed`, `billing_run.sent`, `invoice.sent`, `invoice.paid`, `invoice.returned`, `webhook.test`.

* **Signatur:** `X-Webhook-Signature: t=<unix>,v1=<hex>` mit `v1 = HMAC_SHA256(secret, t + "." + body)`. Bitte den Zeitstempel prüfen (z. B. ±5 Minuten). Nach einer Rotation gilt das alte Secret 24 h parallel (`X-Webhook-Signature-Previous`).
* **Zustellung:** Antwort `2xx` = erfolgreich. Sonst Wiederholung nach 1 min, 5 min, 30 min, 2 h, 6 h, danach `failed`. Mit `…/deliveries` einsehbar, mit `…/redeliver` erneut auslösbar; `…/test` sendet ein Testereignis.
* **Sicherheit:** Ziele in privaten oder lokalen Netzen werden abgelehnt; Weiterleitungen werden nicht verfolgt.
* Doppelte Zustellung ist möglich – bitte über den Header `X-Webhook-Id` deduplizieren. `X-Webhook-Event` nennt das Ereignis.

## 9. Bekannte Einschränkungen der Beta

* Noch nicht umgesetzt: die Webhooks `readings.gap_detected`, `sync.warning` und `invoice.failed` sowie ein separater Energieblock (Netzbezug/Einspeisung gesamt) auf der Rechnung.
* Der Storno hat keine eigene Nummer.
* Kein Datenaustausch mit dem Netzbetreiber (EDA), keine Buchhaltungsexporte, keine Mehrfachteilnahme-Abrechnung; Teilnahmefaktoren werden nicht verrechnet, abgerechnet wird, was der Netzbetreiber als Messwert liefert.
* Die Zuordnung von `reststrom_kwh` bei Einspeisung ist noch fachlich zu bestätigen.
* Es gibt noch keine Abruf-Schnittstelle für Nutzungszahlen; die Auswertung erfolgt bei uns.

## 10. Schnellstart

```
KEY=sk_test_…   # von uns erhalten
B=https://api.eegwn.at/api/v1/service
EEG=<eeg_id aus /ping>

curl -H "X-API-Key: $KEY" $B/ping

curl -X PUT -H "X-API-Key: $KEY" -H "Content-Type: application/json" $B/eegs/$EEG/members/M-1001 -d '{
  "name1": "Maria Muster", "email": "maria@example.org", "iban": "AT611904300234573201",
  "business_role": "privat",
  "zaehlpunkte": [{"zaehlpunkt": "AT0010000000000000001000000000001", "energierichtung": "CONSUMPTION", "registriert_seit": "2026-01-01"}]
}'

curl -X POST -H "X-API-Key: $KEY" -H "Content-Type: application/json" $B/eegs/$EEG/readings -d '{
  "readings": [{"zaehlpunkt": "AT0010000000000000001000000000001", "zeitpunkt": "2026-10-01T00:00:00+02:00",
                "eigendeckung_kwh": 0.08}]
}'

curl -X POST -H "X-API-Key: $KEY" -H "Idempotency-Key: run-2026-10" -H "Content-Type: application/json" \
  $B/eegs/$EEG/billing-runs -d '{"period_start": "2026-10-01", "period_end": "2026-10-31", "preview": true}'
```
