package importer

import (
	"strconv"
	"strings"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// eegfaktura-Stammdatenexport ("<RC-Nr>-EEG-Masterdata-<Datum>.xlsx"): ein Blatt "Mitglieder"
// mit einer Zeile je Zählpunkt (Mitgliedsdaten wiederholt) und Spaltenköpfen in Zeile 0, z. B.
//
//	Mit. Nr. | Name 1 | Name 2 | Titel | Status | … | E-Mail | Telefonnummer | Ust. | IBAN. | Kontoinhaber |
//	Bankname | DebitType | Mandat-Ref. | Mandat-Dat. | PLZ | Ort | Straße | HausNr. | … | teilnahme als | … |
//	Zählpunkt | ZP-Status | ZpNr. | Zählpunktname | registriert | Bezugsrichtung | Teilnahme Fkt. | … |
//	PLZ | Ort | Straße | HausNr. | aktiviert | deaktiviert | Zp. Tarifname | Umspannwerk
//
// Die Spalten werden über die Köpfe gefunden, nicht über feste Positionen. PLZ/Ort/Straße/HausNr.
// kommen zweimal vor: zuerst die Anschrift des Mitglieds, danach der Standort des Zählpunkts.
// Ein zweites Blatt (Kurzname der Gemeinschaft) enthält nur die EEG und wird nicht gelesen.

// vienna: Stichtag für "deaktiviert" ist der Wiener Kalendertag.
var vienna = func() *time.Location {
	if l, err := time.LoadLocation("Europe/Vienna"); err == nil {
		return l
	}
	return time.FixedZone("CET", 3600)
}()

// isEegfakturaHeader erkennt den eegfaktura-Export an seiner Kopfzeile im Blatt "Mitglieder"
// (das interne Format hat dort "Mitglieds-Nr" und ein eigenes Blatt "Zählpunkte").
func isEegfakturaHeader(header []string) bool {
	h := newHeaderIndex(header)
	return h.col("mit. nr", 1) >= 0 && h.col("zählpunkt", 1) >= 0 && h.col("zp-status", 1) >= 0
}

type headerIndex map[string][]int

func normHeader(s string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(s)), ".")
}

func newHeaderIndex(header []string) headerIndex {
	h := headerIndex{}
	for i, c := range header {
		k := normHeader(c)
		if k != "" {
			h[k] = append(h[k], i)
		}
	}
	return h
}

// col liefert die Spalte des n-ten Vorkommens (ab 1) eines Kopfes oder -1.
func (h headerIndex) col(name string, n int) int {
	if idx := h[normHeader(name)]; len(idx) >= n {
		return idx[n-1]
	}
	return -1
}

// parseEegfakturaRows liest die Zeilen des Blatts "Mitglieder". Übernommen werden nur Zählpunkte
// mit ZP-Status ACTIVE, die nicht schon deaktiviert sind (deaktiviert ≤ stichtag); in eegfaktura
// angelegte, angemeldete oder abgelehnte Zählpunkte (INIT, PENDING, INVALID) und inaktive fehlen
// wie beim EDA-Portal-Export, der ebenfalls nur aktivierte Zählpunkte übernimmt.
func parseEegfakturaRows(rows, raw [][]string, stichtag time.Time) []domain.StammdatenRow {
	if len(rows) == 0 {
		return nil
	}
	h := newHeaderIndex(rows[0])
	tag := stichtag.Format("2006-01-02")
	var result []domain.StammdatenRow
	for r := 1; r < len(rows); r++ {
		row := rows[r]
		get := func(name string, n int) string {
			if i := h.col(name, n); i >= 0 && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		date := func(name string) string {
			return dateValue(get(name, 1), cellAt(raw, r, h.col(name, 1)))
		}
		nr, zp := get("Mit. Nr.", 1), strings.ReplaceAll(get("Zählpunkt", 1), " ", "")
		if nr == "" || zp == "" {
			continue
		}
		if !strings.EqualFold(get("ZP-Status", 1), "ACTIVE") {
			continue
		}
		if d := isoDate(date("deaktiviert")); d != "" && d <= tag {
			continue
		}
		// Beginn der Teilnahme: "aktiviert" (Aktivierung in der Gemeinschaft), sonst "registriert"
		seit := date("aktiviert")
		if seit == "" {
			seit = date("registriert")
		}
		faktor := 100.0 // leer = volle Teilnahme
		if v := get("Teilnahme Fkt", 1); v != "" {
			faktor = parsePercent(v)
		}
		result = append(result, domain.StammdatenRow{
			MitgliedsNr:         nr,
			Name1:               get("Name 1", 1),
			Name2:               get("Name 2", 1),
			Titel:               get("Titel", 1),
			Email:               get("E-Mail", 1),
			Telefon:             get("Telefonnummer", 1),
			IBAN:                get("IBAN", 1),
			Kontoinhaber:        get("Kontoinhaber", 1),
			Bankname:            get("Bankname", 1),
			SepaMandatDatum:     date("Mandat-Dat"),
			BeitrittsDatum:      date("Mitglied seit"),
			BusinessRole:        eegfakturaRolle(get("teilnahme als", 1)),
			Strasse:             joinStrasse(get("Straße", 1), get("HausNr", 1)),
			Plz:                 get("PLZ", 1),
			Ort:                 get("Ort", 1),
			Zaehlpunkt:          zp,
			Zaehlpunktstatus:    "ACTIVATED",
			Energierichtung:     strings.ToUpper(get("Bezugsrichtung", 1)),
			ZugeteilteMenugePct: faktor,
			ParticipationFactor: faktor,
			RegistriertSeit:     seit,
			MPStrasse:           joinStrasse(get("Straße", 2), get("HausNr", 2)),
			MPPlz:               get("PLZ", 2),
			MPOrt:               get("Ort", 2),
			MPUmspannwerk:       get("Umspannwerk", 1),
			MPAnlagenname:       get("Zählpunktname", 1),
			MPNotiz:             eegfakturaNotiz(get("ZpNr", 1), get("WechselrichterNr", 1)),
		})
	}
	return result
}

// eegfakturaNotiz fasst Zählernummer(n) und Wechselrichter-Nummer(n) für die Notiz des
// Zählpunkts zusammen; eegabrechnung hat dafür keine eigenen Felder.
func eegfakturaNotiz(zaehler, wechselrichter string) string {
	var teile []string
	if zaehler != "" {
		teile = append(teile, "Zählernummer (eegfaktura): "+zaehler)
	}
	if wechselrichter != "" {
		teile = append(teile, "Wechselrichter (eegfaktura): "+wechselrichter)
	}
	return strings.Join(teile, "; ")
}

func joinStrasse(strasse, nr string) string {
	return strings.TrimSpace(strasse + " " + nr)
}

// parsePercent liest "60 %", "60,5%" oder "60".
func parsePercent(s string) float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	v, _ := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	return v
}

// isoDate bringt "2026-08-11" oder "11.8.2026" in die Form JJJJ-MM-TT ("" wenn unlesbar).
func isoDate(s string) string {
	for _, f := range []string{"2006-01-02", "2.1.2006", "02.01.2006"} {
		if t, err := time.Parse(f, strings.TrimSpace(s)); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

// eegfakturaRolle übersetzt "teilnahme als" in die Geschäftsrolle von eegabrechnung.
// Unbekannte Werte ergeben "" (der Import setzt dann "privat", wie bei den anderen Formaten).
// Gemeinden bewusst nicht: ob BgA oder hoheitlich, ist aus eegfaktura nicht ablesbar.
func eegfakturaRolle(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	switch {
	case v == "privat" || v == "privatperson":
		return "privat"
	case strings.Contains(v, "kleinunternehm"):
		return "kleinunternehmer"
	case strings.Contains(v, "buchführ"):
		return "landwirt"
	case strings.Contains(v, "landwirt"):
		return "landwirt_pauschaliert"
	case strings.Contains(v, "verein"):
		return "verein"
	case strings.Contains(v, "unternehm") || strings.Contains(v, "firma") || strings.Contains(v, "gewerb"):
		return "unternehmen"
	}
	return ""
}
