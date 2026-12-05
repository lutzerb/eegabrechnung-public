# eegabrechnung

Selbst gehostete Abrechnungsplattform für österreichische Energiegemeinschaften:
Mitglieder, Zählpunkte, Energiedaten, Rechnungen, SEPA und EDA-Marktkommunikation in einem System.

Das Projekt ist für Betreiber gedacht, die ihre EEG nicht mit Excel, Mail-Threads und mehreren Insellösungen führen wollen, aber auch kein überdimensioniertes ERP einführen möchten.

## Motivation

Energiegemeinschaften sind fachlich und gesellschaftlich eine sehr spannende Sache. In der Praxis ist die laufende Abrechnung aber oft überraschend aufwändig: Mitglieder, Zählpunkte, Energiedaten, Rechnungen, Gutschriften, SEPA und Marktkommunikation müssen sauber zusammenpassen.

Es gibt bereits kommerzielle Anbieter am Markt. Für größere Setups kann das sinnvoll sein. Für kleine Energiegemeinschaften werden die laufenden Abrechnungskosten aber oft unverhältnismäßig hoch und machen das Modell damit operativ unattraktiver, als es eigentlich sein müsste.

Auch bestehende Open-Source- oder Source-Available-Ansätze haben mich persönlich nicht überzeugt. `eegfaktura` war für mich kein guter Ausgangspunkt, weil es nach meinem Eindruck nicht wirklich `out of the box` lief, wenn man das Repository einfach von GitHub klont, und weil mir dort einige Komfortfunktionen gefehlt haben, die ich in `eegabrechnung` für den echten Betrieb wichtig finde.

Genau aus dieser Motivation ist `eegabrechnung` entstanden: ein Werkzeug, das für reale österreichische Energiegemeinschaften praktikabel ist, selbst gehostet werden kann und gerade auch für kleinere Betreiber eine vernünftige Alternative sein soll.

## Für wen das gedacht ist

- Energiegemeinschaften in Österreich jeder Größe: vom kleinen Verein bis zur großen Gemeinschaft mit vielen Mitgliedern und Zählpunkten (auch im Betrieb mit größeren Gemeinschaften erprobt)
- Vereine, Hausgemeinschaften und Initiativen mit wenig interner IT-Kapazität
- Gemeinschaften, die von einem anderen System oder von Excel-Listen umsteigen wollen (siehe [Umstieg von einem anderen System](#umstieg-von-einem-anderen-system))
- Dienstleister, die EEGs technisch oder operativ betreuen
- Betreiber, die ein selbst hostbares System mit nachvollziehbarem Datenmodell wollen

## Was das Tool heute abdeckt

- Mitglieder- und Zählpunktverwaltung
- XLSX-Import und automatische EDA-Datenübernahme
- Tarifpläne und periodische Abrechnung
- mehrere parallele Tarifpläne mit Standardtarif und Zuweisung pro Mitglied
- Individuelle Tarif-Overrides pro Mitglied (eigener Arbeitspreis, reduzierte oder erlassene Fixkosten)
- Zählpunktsgebühr (Gebühr je aktivem Zählpunkt eines Mitglieds) und optionale Servicegebühr pro kWh
- automatische Abrechnungsläufe (Auto-Billing) mit Datenvollständigkeitsprüfung
- PDF-Rechnungen, Gutschriften und SEPA-Dateien, wahlweise im individuell gestaltbaren Rechnungsdesign
- automatischer Zahlungsabgleich per CAMT.053-Kontoauszug (markiert Rechnungen als bezahlt) und Import von SEPA-Rücklastschriften (CAMT.054)
- DATEV/XLSX-Buchhaltungsexport (mit Kundenkonto als Debitorenkonto)
- Einnahmen-Ausgaben-Buchhaltung für Vereine (wirtschaftlicher Geschäftsbetrieb, bis € 700.000 Umsatz)
- Onboarding-Portal für neue Mitglieder (inkl. manuell erstellbarem Anmeldelink durch Admins)
- Mitgliederportal (Magic Link, optional zusätzlich Passwort) mit Selbstbedienung (IBAN-Änderung mit neuem SEPA-Mandat, E-Mail-Änderung mit Bestätigungslink) und einem Login für alle Gemeinschaften eines Mitglieds
- EDA-Prozesse für Anmeldung, Widerruf, Teilnahmefaktor, Datenanforderung und Zählpunktliste, inklusive Abgleich der Zählpunktdaten gegen die Netzbetreiber-Liste
- automatische Plausibilitätswarnungen (vertauschte Energierichtung eines Zählpunkts, Ungleichgewicht zwischen Bezug und Einspeisung)
- automatische Mitglieder-Benachrichtigung bei fehlendem Smartmeter (§16e ElWOG)
- E-Mail-Kampagnen an Mitglieder mit Platzhaltersubstitution und Anhängen
- E-Mail-Protokoll: jeder Versand (Rechnungen, Kampagnen, Onboarding, EDA) wird nachvollziehbar geloggt
- Zählpunkt-Notizen und SEPA-Mandat-PDF
- Gemeinschaftstypen EEG, GEA, Bürgerenergiegemeinschaft (BEG) sowie neu (Gerüst, siehe [Grenzen](#grenzen-und-ehrliche-hinweise)) Peer-to-Peer (P2P) und Eigenversorgungsanlage (EVA); bei BEG, P2P und EVA mit mehreren Netzbetreibern und zählpunktweisem EDA-Routing
- mehrere Organisationen/Kunden mit eigener Domain in einer Instanz (White-Label, strikt mandantengetrennt)
- Backup und selektive Wiederherstellung einer EEG (JSON-Snapshot, wählbare Bereiche)

## Umstieg von einem anderen System

Ein laufender Betrieb muss nicht bei null anfangen. Mit den vorhandenen Import- und Abgleichwerkzeugen lässt sich eine bestehende Energiegemeinschaft in der Regel ohne Neuerfassung per Hand übernehmen:

1. **Stammdaten**: Mitglieder und Zählpunkte per XLSX-Vorlage in einem Schritt anlegen (Massenanlage, inkl. Beitritts-/Austrittsdaten, IBAN und Zählpunkt-Adresse).
2. **Energiedaten**: Messwerte aus EDA-Portal-Exporten per XLSX importieren, mit Vorschau, Konflikterkennung und Qualitätsfilter (auch Exporte einer BEG mit mehreren Netzbetreibern). Wer bereits mit der Gemeinschafts-ID und Zustimmungen arbeitet, kann zusätzlich beim Netzbetreiber nachfordern: historische Daten für alle aktiven Registrierungsperioden, oder gezielt nur die Zeiträume, in denen Messwerte fehlen.
3. **Zählpunktdaten abgleichen**: Die Zählpunktliste des Netzbetreibers (`EC_PODLIST`) wird gegen die gespeicherten Daten verglichen (Teilnahmefaktor, Energierichtung, Consent-ID, Anlagentyp, Registrierung). Abweichungen werden als Änderungsvorschläge angezeigt und erst nach Freigabe übernommen. So lassen sich auch fehlende `ConsentId`s für spätere Widerrufe nachziehen, ohne bestehende Zustimmungen neu einzuholen.
4. **Tarife und Rechnungen**: Tarifpläne, Rechnungsnummern-Startwert und Kundenkonto-Startnummern lassen sich so setzen, dass die bisherige Nummerierung nahtlos weiterläuft.
5. **Sicherheitsnetz**: Datenabdeckung und Lückenerkennung zeigen, ob nach dem Import alles vollständig ist; ein JSON-Backup mit selektiver Wiederherstellung erlaubt, einzelne Bereiche gefahrlos zu wiederholen.

Hinweis: Wie der Wechsel der EDA-Anbindung (Marktpartner-ID, Postfach, bestehende Zustimmungen beim Netzbetreiber) ablaufen muss, hängt vom bisherigen Betreiber und vom Netzbetreiber ab und ist vorab mit beiden zu klären. Die Werkzeuge oben erleichtern die Datenübernahme, ersetzen diese Abstimmung aber nicht.

## Screenshots

Die folgenden Screenshots stammen aus der Demo-EEG im System.

### Dashboard

![Demo-EEG Dashboard](docs/screenshots/eeg-dashboard.png)

### Mitglieder und Zählpunkte

![Mitgliederliste](docs/screenshots/members-list.png)

### Abrechnung

![Billing](docs/screenshots/billing.png)

### Auswertungen

![Auswertungen Monat](docs/screenshots/reports-month.png)

### EDA-Prozesse

![EDA Prozesse](docs/screenshots/eda.png)

### Buchhaltung

![Accounting](docs/screenshots/accounting.png)

### Öffentliches Onboarding

![Onboarding](docs/screenshots/onboarding-public.png)

## Warum das für EEGs interessant ist

Eine EEG hat typischerweise dieselben operativen Reibungen:

- Mitgliedsdaten und Zählpunkte müssen konsistent bleiben
- Netzbetreiber-Daten kommen unregelmäßig und in verschiedenen Formaten
- Rechnungen, Gutschriften und Lastschriften müssen nachvollziehbar sein
- Marktkommunikation über EDA ist fachlich nötig, aber operativ mühsam
- für kleine Betreiber sind klassische ERP- oder Utility-Systeme oft zu schwergewichtig

`eegabrechnung` adressiert genau diesen Bereich: schlanke, selbst hostbare EEG-Verwaltung mit Fokus auf Österreich und auf reale operative Workflows.

## Funktionsüberblick

### Mitglieder und Zählpunkte

- Stammdaten inkl. IBAN, UID, Beitritts- und Austrittsdatum
- automatische Mitgliedsnummern und frei vergebbares Kundenkonto je Mitglied (pro EEG eindeutig, mit Startnummer und Sammelvergabe über mehrere EEGs)
- optionaler Anzeigename (Alias) je EEG; auf Rechnungen, SEPA und Beitrittserklärung bleibt der rechtliche Name
- Lebenszyklus-Status für Mitglieder und Zählpunkte
- vollständige Anmelde-/Abmelde-Historie je Zählpunkt
- Zählpunkt-Wiederverwendung bei Mieterwechsel (historische Messdaten bleiben erhalten)
- Notizfeld und optionale Standort-Adresse pro Zählpunkt
- Zusatzzähler: manuell abgelesene Nebenzähler (z. B. Wärmepumpe) mit eigener Rechnungszeile (optional pro EEG aktivierbar)
- Mitglieder-werben-Mitglieder: persönlicher Empfehlungslink, Bonus fließt automatisch in die nächste Abrechnung
- globale Suche über Mitglieder, Zählpunkte und Rechnungen
- Mehrfachteilnahme nach EAG
- automatischer Widerrufs-Workflow (CM_REV_SP) für austretende Mitglieder

### Energiedaten

- XLSX-Import mit Vorschau und Konflikterkennung
- automatische Übernahme eingehender EDA-Messdaten (inkl. korrekter Behandlung von G.01T bei Mehrfachteilnahme)
- historische Datenanforderung beim Netzbetreiber (auch als Mehrfachabfrage über ausgewählte Mitglieder/Zählpunkte, nur aktive Perioden oder gezielte Nachforderung fehlender Daten)
- Datenabdeckung und Lücken-Erkennung, optional mit E-Mail-Warnung bei fehlenden Messwerten (Gap-Alert)
- Messwerte-Debug-Tool: Rohdaten je Zählpunkt inklusive OBIS-Aufschlüsselung und Qualitätsstufen
- automatische Warnung, wenn eingehende Messdaten nicht zur hinterlegten Energierichtung eines Zählpunkts passen (vertauschte Zählpunkte)

### Abrechnung und Rechnungen

- Tarifpläne mit verschiedenen Granularitäten; mehrere Pläne parallel (ein Standardtarif, übrige per Mitglied zuweisbar). Auflösung: Individualtarif > zugewiesener Plan > Standardtarif
- echtes Time-of-Use-Billing: jede 15-Minuten-Messung wird mit dem zu ihrem Zeitpunkt gültigen Tarif bepreist
- individuelle Tarif-Overrides pro Mitglied (eigener Arbeitspreis, reduzierte/erlassene Fixgebühren) unabhängig vom EEG-Standardtarif
- Zählpunktsgebühr — Fixbetrag je aktivem Zählpunkt eines Mitglieds, immer als eigene Rechnungszeile
- Servicegebühr pro kWh (Bezug/Einspeisung) als eigene Rechnungszeile; Gebührenzeilen mit 0,00 € je Gebührenart wahlweise anzeigbar
- Fixgebühren wahlweise pro angefangenem Kalendermonat oder einmal pro Abrechnungslauf
- Abrechnungsläufe mit Zeitraumsschutz
- konfigurierbare Warnung bei Ungleichgewicht zwischen Bezugs- und Einspeisungssumme (Hinweis auf fehlende Messdaten, blockiert die Abrechnung nicht)
- konfigurierbarer Zahlungshinweis auf Rechnungen (SEPA-Lastschrift, Überweisung oder kein Hinweis)
- Draft-, Finalisierungs- und Storno-Workflow
- PDF-Rechnungen und Gutschriften; zweites, frei gestaltbares Rechnungsdesign (Akzentfarbe, Schrift, Logo, Spalten, Verbrauchsgrafik, Fußzeile) mit Live-Vorschau
- anpassbarer E-Mail-Text für den Rechnungsversand
- automatischer Mailversand mit wiederverwendeter SMTP-Verbindung beim Massenversand
- SMTP-Anmeldung per Microsoft-365-OAuth (XOAUTH2) mit der eigenen App-Registrierung der Energiegemeinschaft, inklusive Verbindungstest und Einrichtungsanleitung
- SEPA pain.001 (Überweisung) und pain.008 (Lastschrift)
- SEPA-Mandat-PDF mit Voranmeldungsfrist (konfigurierbar, Standard 14 Tage)
- Zahlungsabgleich per CAMT.053-Kontoauszug — markiert passende Rechnungen automatisch als bezahlt
- SEPA-Rücklastschriften: manuell erfassen oder per CAMT.054 importieren, Hinweis im Dashboard
- Auto-Billing: täglicher Scheduler legt für aktivierte EEGs Entwurfsläufe an (nur bei vollständigen Messdaten) und benachrichtigt per E-Mail

### Buchhaltung und Auswertung

- DATEV-Export (Debitorenkonto = Kundenkonto des Mitglieds, sonst Präfix + Mitgliedsnummer)
- XLSX-Buchungsjournal
- Energieberichte pro EEG und pro Mitglied (Jahr/Quartal/Monat/Tag/15 Min, anpassbare Diagrammfarben)
- optionale 7-Tage-Prognose (Compose-Profil `forecast`)
- OeMAG-Marktpreisintegration

### Einnahmen-Ausgaben-Buchhaltung

EEGs als Verein können ihre steuerliche Buchhaltung direkt im System führen:

- Kontenplan mit konfigurierbaren Konten (Einnahmen, Ausgaben, Sonstig)
- Buchungsjournal mit Belegdatum, Zahlungsdatum und Beleg-Upload
- Saldenliste und Jahresabschluss (Überschussrechnung nach §4 Abs. 3 EStG)
- Umsatzsteuervoranmeldung (UVA) mit Kennzahlen und FinanzOnline-XML-Export
- Jahreserklärungen U1 und K1 als Datenbasis
- automatischer Import von EEG-Ausgangsrechnungen als Buchungen
- Bankimport (MT940/CAMT.053) mit Buchungszuordnung
- Unterstützung für Reverse Charge (§2 Z 2 UStBBKV und §22 UStG)
- Audit-Trail für alle Buchungsänderungen (Anlegen, Ändern, Löschen) nach BAO §131; Soft-Delete mit Pflichtangabe eines Löschgrunds; EEG-weites Änderungsprotokoll

### Onboarding und Portal

- öffentliches Beitrittsformular mit E-Mail-Verifizierung und SEPA-Mandat-Erfassung
- alternativ: manuell durch den Admin erstellter Anmeldelink, ohne dass sich das Mitglied selbst über das öffentliche Formular meldet
- Admin-Freigabe und automatische Anlage von Mitgliedern und Zählpunkten
- automatische Benachrichtigung, wenn der Netzbetreiber laut Rückmeldung noch keinen fernauslesbaren Zähler installiert hat (§16e ElWOG, 2-Monats-Frist)
- optional konfigurierbare Frage "Wie sind Sie auf uns aufmerksam geworden?" im Beitrittsformular
- Mitgliederportal mit Magic Link (optional zusätzlich E-Mail + Passwort), Rechnungen und Energieübersicht (wahlweise eigene Quote oder volle EEG-Energie); optionaler Tab "Gemeinschaft" mit EEG-weiten Kennzahlen; ein Login für alle Gemeinschaften mit Umschalter
- Selbstbedienung im Portal: IBAN-Änderung mit neu signiertem SEPA-Mandat (alte Mandate bleiben als Historie erhalten) und E-Mail-Änderung mit Bestätigungslink an die neue Adresse
- Hinweis auf das Mitgliederportal in Rechnungs- und Willkommensmails
- E-Mail-Kampagnen an Mitglieder mit Zielgruppenauswahl, Platzhaltern und Anhängen
- E-Mail-Protokoll pro EEG: Status, Empfänger und Fehlermeldung jedes Versands nachvollziehbar

### EDA-Marktkommunikation

Im Zentrum stehen derzeit Online-Anmeldung, Teilnahmefaktoränderung, Zählpunktlistenabfrage, Messdatenanforderung und Zustimmungswiderruf. Die eingehende Zählpunktliste (`EC_PODLIST`) wird gegen die gespeicherten Zählpunktdaten (Teilnahmefaktor, Energierichtung, Consent-ID, Anlagentyp, Registrierung) abgeglichen; Abweichungen erscheinen als Änderungsvorschläge zur Freigabe, bei mehreren Netzbetreibern mit Aktualitätsanzeige je Netzbetreiber. Prozesse sind aufklappbar und zeigen den Nachrichtenverlauf samt XML-Vorschau. Die Prozessnamen folgen der offiziellen ebutilities-Prozessliste; einzig `EC_PRTFACT_CHG` wird intern als Kurzform des offiziellen Namens `EC_PRTFACT_CHANGE` verwendet.

### Ausgehende EDA-Prozesse

| Prozess | Tatsächlich erzeugte Nachricht | Was der Prozess fachlich tut |
|---|---|---|
| `EC_REQ_ONL` | `CMRequest 01.30` mit `MessageCode=ANFORDERUNG_ECON` | Startet die Online-Anmeldung eines Zählpunkts zur Energiegemeinschaft. |
| `EC_PRTFACT_CHG` (offiziell `EC_PRTFACT_CHANGE`) | `ECMPList 01.10` (ab 05.10.2026: `01.20`) mit `MessageCode=ANFORDERUNG_CPF` | Ändert den Teilnahmefaktor eines bereits zugeordneten Zählpunkts. |
| `CR_REQ_PT` | `CPRequest 01.12` mit `MessageCode=ANFORDERUNG_PT` | Fordert historische Zählpunktdaten bzw. Messwerte für einen Zeitraum an. |
| `EC_PODLIST` | `CPRequest 01.12` mit `MessageCode=ANFORDERUNG_ECP` | Fordert die aktuelle Zählpunktliste der Energiegemeinschaft beim Netzbetreiber an. |
| `CM_REV_SP` | `CMRevoke 01.10` mit `MessageCode=AUFHEBUNG_CCMS` | Widerruft eine zuvor erteilte Zustimmung. Dieser Prozess wird insbesondere beim Austritt eines Mitglieds verwendet und setzt eine gespeicherte `ConsentId` voraus. |

Im SMTP-Betreff werden die edanet-`Prozess-Id`-Mappings datumsgesteuert verwendet (Marktprozesse-Update vom Oktober 2026, Stichtag 05.10.2026, ohne Neudeployment):

| Prozess | bis 04.10.2026 | ab 05.10.2026 |
|---|---|---|
| `EC_PRTFACT_CHG` | `EC_PRTFACT_CHANGE_01.00` | `EC_PRTFACT_CHANGE_01.10` |
| `EC_REQ_ONL` | `EC_REQ_ONL_02.30` | `EC_REQ_ONL_02.40` |
| `CR_REQ_PT` | `CR_REQ_PT_04.10` | `CR_REQ_PT_04.30` |
| `EC_PODLIST` | `EC_PODLIST_01.00` | `EC_PODLIST_02.10` |
| `CM_REV_SP` | `CM_REV_SP_01.00` | `CM_REV_SP_01.30` |

Das Schema 01.20 der ECMPList verlangt ein zusätzliches Feld `DataType`; dessen genauer Wert ist noch mit EDA GmbH/Netzbetreiber zu bestätigen.

### Eingehende EDA-Nachrichten

| Eingehende Nachricht | Was die Verarbeitung im System tut |
|---|---|
| `CMNotification` | Verarbeitet Rückmeldungen im Anmelde- und Widerrufspfad: `ANTWORT_ECON` als Zwischenrückmeldung, `ZUSTIMMUNG_ECON` als Zustimmung, `ABLEHNUNG_ECON` als Ablehnung sowie `AUFHEBUNG_CCMS_OK` bzw. `AUFHEBUNG_CCMS_ABGEL` für den Widerruf. |
| `CPDocument` | Verarbeitet Status- und Bestätigungsnachrichten des Netzbetreibers wie `ERSTE_ANM`, `FINALE_ANM`, `ABSCHLUSS_ECON` und Ablehnungen und setzt den zugehörigen Prozessstatus entsprechend. |
| `ECMPList` | Verarbeitet `SENDEN_ECP` als Antwort bzw. Push der aktuellen Zählpunktliste und backfilled dabei fehlende `ConsentId`s. `ABSCHLUSS_ECON` bestätigt final eine Anmeldung und aktualisiert u. a. `registriert_seit` und `ConsentId`. |
| `DATEN_CRMSG` | Importiert eingehende Messdaten in das System und schließt zugehörige Datenanforderungen ab. |
| `CM_REV_CUS` (`AUFHEBUNG_CCMS`) | Kunde widerruft seine Zustimmung über den Netzbetreiber. Markiert den ursprünglichen Anmeldeprozess als `completed`, setzt `abgemeldet_am` auf dem Zählpunkt aus dem `ConsentEnd`-Datum. |
| `CM_REV_IMP` (`AUFHEBUNG_CCMS_IMP`) | Netzbetreiber hebt die Anmeldung wegen Unmöglichkeit auf (z. B. Zählpunkt-Übertragung). Gleiche Effekte wie `CM_REV_CUS`, zusätzlich wird eine Operator-E-Mail zur Information versendet. |
| unaufgeforderte NB-Widerrufe (z. B. `AUFHEBUNG_CCMI`) | Auch Widerrufe ohne eigenen vorausgehenden `CM_REV_SP`-Prozess (etwa nach einem Lieferantenwechsel am Zählpunkt) werden automatisch verarbeitet: Zuordnung über Zählpunkt und `ConsentId`, Abmeldedatum wird gesetzt, bei unfreiwilligen Varianten wird der Betreiber per E-Mail informiert. |
| `EDASendError` | Verarbeitet Gateway- oder Versandfehler und markiert den betroffenen Prozess bzw. die Nachricht als Fehlerfall. |

Fachlich wichtig: Die Abmeldung erfolgt ausschließlich über den Zustimmungswiderruf `CM_REV_SP` beziehungsweise den Mitglieder-Austritt, der daraus automatisch Widerrufe für alle aktiven Zählpunkte erzeugt. Eine gespeicherte `ConsentId` (aus der Anmeldebestätigung) ist dafür Voraussetzung.

### PONTON X/P als zusätzlicher Übertragungsweg

Neben E-Mail kann je EEG PONTON X/P (AS4) gewählt werden. Der Messenger läuft samt eigener Datenbank über das Compose-Profil `ponton` und empfängt wahlweise selbst oder über den separaten Listener (Profil `ponton-listener`). Die Einrichtung beschreibt [docs/11-eda.md](docs/11-eda.md).

Stand: Das Compose-Setup startet, Verwaltungsoberfläche und Empfangsport sind erreichbar. Unsere Anbindung ist gegen eine Nachbildung des dokumentierten Http Adapters getestet. Ein Nachrichtenaustausch über einen lizenzierten Messenger mit der EDA ist **noch nicht erprobt**; dafür braucht es Lizenz, Zertifikate und die Freischaltung durch die EDA.

## Architektur in Kurzform

- `web/`: Next.js 16 Frontend
- `api/`: Go REST API
- `api/cmd/worker/`: separater EDA-Worker
- `docker-compose.yaml`: Postgres, API, Web, optionale Profile für EDA, Caddy und Tests

Der Standardweg ist Selbsthosting via Docker Compose.

## Welche Infrastruktur man dafür braucht

Für den Betrieb braucht es keine große Spezialinfrastruktur. In vielen Fällen reicht bereits:

- ein kleiner VPS
- oder ein eigener Server bzw. Mini-PC zuhause
- Docker und Docker Compose
- genügend Speicherplatz für Datenbank, Dokumente und Rechnungs-PDFs

Für kleine bis mittlere Energiegemeinschaften ist der Ressourcenbedarf grundsätzlich überschaubar. Wichtiger als rohe Rechenleistung sind ein stabiler Betrieb und eine saubere Datensicherung.

Besonders wichtig ist:

- regelmäßige Backups der PostgreSQL-Datenbank
- Sicherung der erzeugten Dokumente und Rechnungs-PDFs
- Aufbewahrung der `.env`-Konfiguration und Secrets an einem sicheren Ort
- idealerweise ein getesteter Restore-Prozess, nicht nur ein Backup

Wer das System zuhause hostet, sollte zusätzlich auf Stromausfallsicherheit, Internetverfügbarkeit und externe Backups achten. Für viele produktive Setups ist deshalb ein kleiner VPS oder dedizierter Server mit sauberer Backup-Strategie meist der robustere Weg.

## Schnellstart

### Voraussetzungen

- Docker (≥ 24)
- Docker Compose v2 (bei Docker Desktop enthalten; bei Linux-Server: `docker compose version` prüfen)

### 1. Repository klonen

```bash
git clone https://github.com/lutzerb/eegabrechnung-public
cd eegabrechnung-public
```

### 2. Konfigurationsdatei anlegen

```bash
cp .env.example .env
```

### 3. Secrets generieren

Alle vier Werte müssen in `.env` eingetragen werden. Die folgenden Befehle erzeugen kryptografisch sichere Zufallswerte:

```bash
echo "JWT_SECRET=$(openssl rand -base64 32)"
echo "NEXTAUTH_SECRET=$(openssl rand -base64 32)"
echo "CREDENTIAL_ENCRYPTION_KEY=$(openssl rand -base64 32)"
echo "POSTGRES_PASSWORD=$(openssl rand -base64 24)"
```

Die Ausgaben direkt in die entsprechenden Zeilen in `.env` eintragen.

### 4. Basis-URL setzen

In `.env` die öffentliche Adresse des Frontends eintragen — wird für Magic-Links im Onboarding und Mitgliederportal benötigt:

```
WEB_BASE_URL=https://meine-eeg.at
```

Für einen lokalen Test ohne öffentliche Domain ist `http://localhost:3001` möglich.

### 5. Starten

```bash
docker compose up --build -d
```

Beim ersten Start werden alle Datenbankmigrationen automatisch eingespielt. Das dauert erfahrungsgemäß 30–60 Sekunden.

### Standard-URLs lokal

| Service | URL |
|---|---|
| Frontend | http://localhost:3001 |
| API | http://localhost:8101 |
| Postgres | localhost:26433 |

### Erster Login

Der Standard-Admin aus den Migrationen lautet:

- E-Mail: `admin@eeg.at`
- Passwort: `admin`

**Das Passwort sollte nach dem ersten Login sofort geändert werden**, bevor das System öffentlich erreichbar ist.

### Nächste Schritte nach dem Login

1. Unter **Einstellungen** die EEG-Stammdaten (Name, Adresse, UID) hinterlegen
2. Tarif und Abrechnungsparameter konfigurieren
3. Mitglieder und Zählpunkte anlegen oder importieren
4. Optional: SMTP-Zugangsdaten für Rechnungsversand in den EEG-Einstellungen hinterlegen

Die ausführliche Ersteinrichtung ist in [`docs/02-erste-schritte.md`](docs/02-erste-schritte.md) beschrieben.

## Update auf eine neue Version

Wenn auf GitHub eine neue Version verfügbar ist, reichen folgende Schritte:

```bash
# 1. Neue Version holen
git pull

# 2. Images neu bauen und Container neu starten
docker compose up --build -d
```

Datenbankmigrationen werden beim Start automatisch eingespielt — kein manueller Eingriff nötig.

**Hinweis:** Wer `docker compose --profile eda up -d` nutzt, muss beim Update denselben Profilaufruf verwenden, damit der EDA-Worker ebenfalls neu gebaut und gestartet wird:

```bash
docker compose --profile eda up --build -d
```

### Was dabei passiert

1. `git pull` holt die aktuellen Commits inkl. aller Code- und Konfigurationsänderungen.
2. `--build` baut nur die Container-Images neu, die sich geändert haben.
3. Die Container werden rolling neu gestartet; bestehende Daten (Postgres-Volume, Dokumente) bleiben unangetastet.
4. Neue Datenbankmigrationen werden beim nächsten API-Start automatisch angewendet.

### Vor dem Update empfohlen

```bash
# Aktuellen Stand sichern (optional, aber empfohlen)
docker exec eegabrechnung-eegabrechnung-postgres-1 \
  pg_dump -U eegabrechnung -Fc eegabrechnung > backup-vor-update.dump
```

Bei größeren Updates lohnt sich ein kurzer Blick in die Commit-History (`git log --oneline HEAD..origin/main` vor dem Pull), um zu sehen, was sich geändert hat.

## Optionale Compose-Profile

| Profil | Zweck |
|---|---|
| `eda` | produktiver EDA-Worker |
| `ponton` | PONTON X/P Messenger mit eigener Datenbank |
| `ponton-listener` | separater PONTON-Listener (optional, zusätzlich zu `ponton`) |
| `caddy` | Reverse Proxy mit TLS |
| `cloudflare` | Cloudflare Tunnel (kein offener Port nötig) |
| `test` | Integrations-Teststack mit Mailpit und FILE-Worker |
| `demo` | Demo-Reset-Job |
| `forecast` | ML-Prognose-Service für die 7-Tage-Prognose auf der Berichte-Seite (benötigt ≥ 200 Stundenwerte historische Messdaten) |

Beispiele:

```bash
docker compose --profile eda up -d
docker compose --profile caddy up -d
docker compose --profile cloudflare up -d
docker compose --profile test up -d
```

## Dokumentation

Ausführlichere Dokumentation liegt unter `docs/`, unter anderem:

- [Installation](docs/01-installation.md)
- [Erste Schritte](docs/02-erste-schritte.md)
- [Abrechnung](docs/07-abrechnung.md)
- [Buchhaltung](docs/09-buchhaltung.md)
- [SEPA](docs/10-sepa.md)
- [EDA](docs/11-eda.md)
- [Mitgliederportal](docs/13-mitgliederportal.md)

## Tests

Das Repo enthält:

- Go-Unit-Tests in `api/internal/...`
- einen Python-Integrationstest-Harness unter `test/`

Der Integrationstest-Harness läuft gegen den Docker-Stack und deckt Billing, SEPA, EDA, Onboarding, Import und Accounting ab.

## Roadmap

Erneuerbare-Energie-Gemeinschaft (EEG), gemeinschaftliche Erzeugungsanlage (GEA) und Bürgerenergiegemeinschaft (BEG) werden unterstützt, inklusive des BEG-Spezialfalls mehrerer Netzbetreiber mit zählpunktweisem EDA-Routing. Peer-to-Peer (P2P, Marktpartner-ID `PP######`) und Eigenversorgungsanlage (EVA, `SC######`) aus der ElWG-Novelle sind als Gemeinschaftstypen angelegt (Stand 10/2026, siehe unten).

Themen, die als Nächstes spannend sind und bei denen ich mich auch über Beiträge freue:

- P2P und EVA laut ElWG-Novelle vollständig ausbauen
  - EDA-Prozessdetails (u. a. `ShareType`, Nahebereich), P2P-Abrechnung (Erzeuger als Rechnungssteller, frei vereinbarter Preis) und EVA-Besonderheiten (alle Zählpunkte beim selben Inhaber)

## Grenzen und ehrliche Hinweise

- Das System ist stark auf den österreichischen EEG-Kontext zugeschnitten.
- Das Verteilungsmodell (statisch/dynamisch) wird EEG-weit festgelegt und bei EDA-Prozessen an den Netzbetreiber gemeldet. Im realen Betrieb erprobt ist bisher nur das dynamische Modell.
- Die BEG-Unterstützung (mehrere Netzbetreiber, zählpunktweises EDA-Routing) ist implementiert, aber noch weniger praxiserprobt als der EEG-/GEA-Betrieb.
- P2P und EVA sind derzeit nur ein Gerüst: Gemeinschaftstyp, Marktpartner-ID-Präfix und Mehrfach-Netzbetreiber-Verhalten wie bei der BEG. Die Prozessdetails der Novelle und eine eigene P2P-/EVA-Abrechnung sind noch nicht umgesetzt; der `ShareType` wird weiterhin wie bei EEG/GEA gesendet. Mehrere Netzbetreiber sind für P2P/EVA offiziell erst ab ca. April 2027 vorgesehen.
- EDA per Mail ist der primäre reale Betriebsweg.
- PONTON X/P ist implementiert, aber noch nicht im Echtbetrieb mit einer aktivierten EDA-Anbindung erprobt; E-Mail bleibt der Standardweg.
- Wer das Tool öffentlich oder produktiv betreibt, sollte TLS, Backups, Monitoring und Secret-Management sauber selbst aufsetzen.

## Support

Das Projekt ist derzeit auf `best effort`-Basis gedacht:

- Issues für reproduzierbare Bugs
- Pull Requests für konkrete Verbesserungen — bitte vorher [CONTRIBUTING.md](CONTRIBUTING.md) lesen (dieses Repository ist ein Spiegel; PRs werden im Hauptrepository übernommen)
- keine garantierten Reaktionszeiten

## Lizenz

Dieses Repository ist **source-available** unter:

- GNU AGPL v3.0 only
- plus Commons Clause License Condition v1.0

Wichtig: Diese Kombination ist **nicht** OSI-open-source. Details stehen in [LICENSE](LICENSE) und [LICENSE-AGPL-3.0.txt](LICENSE-AGPL-3.0.txt).

### Praktisch gesprochen

Erlaubt ist insbesondere:

- Nutzung der Software durch Energiegemeinschaften jeglicher Rechtsform für den eigenen Betrieb
- Selbsthosting und interner Einsatz durch Vereine, Genossenschaften, GmbHs, Gemeinden oder sonstige EEG-Träger
- Anpassung des Codes für den eigenen Einsatz
- Weiterentwicklung und Beiträge zum Projekt im Rahmen der Lizenz

Nicht erlaubt ist insbesondere:

- ein SaaS-Angebot auf Basis dieses Codes, für das Dritte bezahlen
- die Organisation oder Durchführung von Abrechnung für Energiegemeinschaften als bezahlte Dienstleistung auf Basis dieser Software
- Hosting-, Consulting- oder Support-Angebote, deren wirtschaftlicher Wert im Wesentlichen aus dieser Software abgeleitet wird, ohne gesonderte Vereinbarung mit dem Rechteinhaber

Diese Beispiele sind nur eine alltagsnahe Zusammenfassung. Maßgeblich ist der Lizenztext in [LICENSE](LICENSE).
