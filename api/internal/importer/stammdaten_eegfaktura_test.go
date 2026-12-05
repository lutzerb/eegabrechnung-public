package importer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// Kopfzeile wie im eegfaktura-Export (Blatt "Mitglieder"), Daten frei erfunden.
var eegfakturaHeader = []string{"Mit. Nr.", "Name 1", "Name 2", "Titel", "Status", "Mitglied seit.", "E-Mail",
	"Telefonnummer", "Ust.", "IBAN.", "Kontoinhaber", "Bankname", "DebitType", "Mandat-Ref.", "Mandat-Dat.",
	"PLZ", "Ort", "Straße", "HausNr.", "", "EEG-Role", "teilnahme als", "Status", "Mitgliedstarif",
	"Beitrittsgebühr (€)", "Beitrittsgebühr Status", "Zählpunkt", "ZP-Status", "ZpNr.", "Zählpunktname",
	"registriert", "Bezugsrichtung", "Teilnahme Fkt.", "WechselrichterNr.", "PLZ", "Ort", "Straße", "HausNr.",
	"aktiviert", "deaktiviert", "Zp. Tarifname", "Umspannwerk"}

func eegfakturaRow(nr, zp, status, richtung, faktor, aktiviert, deaktiviert, rolle string) []string {
	return []string{nr, "Max", "Muster", "DI", "aktiv", "2025-01-01", "max@example.at",
		"+43 660 0000000", "", "AT00 0000 0000 0000 0000", "Maria Muster", "Testbank", "CORE", "REF1", "2025-02-01",
		"8020", "Graz", "Hauptstraße", "1/2", "", "EEG_USER", rolle, "aktiv", "Mitgliedsbeitrag",
		"", "", zp, status, "", "Dach West",
		"2025-03-01", richtung, faktor, "", "8051", "Graz-Gösting", "Feldweg", "7",
		aktiviert, deaktiviert, "Bezugstarif", "0TEST1-00001z"}
}

func TestEegfaktura_Header(t *testing.T) {
	if !isEegfakturaHeader(eegfakturaHeader) {
		t.Fatal("eegfaktura-Kopfzeile nicht erkannt")
	}
	if isEegfakturaHeader([]string{"Mitglieds-Nr", "Name1", "Name2", "E-Mail"}) {
		t.Fatal("internes Format fälschlich als eegfaktura erkannt")
	}
}

func TestEegfaktura_Rows(t *testing.T) {
	stichtag := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	rows := [][]string{eegfakturaHeader,
		eegfakturaRow("TE000001", "AT0000000000000000000000000000001", "ACTIVE", "CONSUMPTION", "60 %", "2026-06-09", "2999-12-31", "Privat"),
		eegfakturaRow("TE000001", "AT0000000000000000000000000000002", "ACTIVE", "GENERATION", "100 %", "", "", "Privat"),
		eegfakturaRow("TE000002", "AT0000000000000000000000000000003", "INACTIVE", "CONSUMPTION", "100 %", "2026-01-01", "2026-04-01", "Privat"),
		eegfakturaRow("TE000003", "AT0000000000000000000000000000004", "ACTIVE", "CONSUMPTION", "100 %", "2026-01-01", "2026-12-01", "Unternehmen"),
		eegfakturaRow("TE000004", "AT0000000000000000000000000000005", "PENDING", "CONSUMPTION", "100 %", "", "", "Privat"),
		eegfakturaRow("TE000005", "AT0000000000000000000000000000006", "INIT", "CONSUMPTION", "100 %", "", "", "Privat"),
		eegfakturaRow("TE000006", "AT0000000000000000000000000000007", "ACTIVE", "CONSUMPTION", "5 %", "2026-01-01", "2027-01-31", "Unternehmen"),
		{""},
	}
	rows[2][28], rows[2][33] = "01/24 - ZAEH0001", "WR000001, WR000002" // ZpNr., WechselrichterNr.
	got := parseEegfakturaRows(rows, rows, stichtag)
	if len(got) != 3 {
		t.Fatalf("want 3 rows (nur aktive, nicht deaktivierte), got %d: %+v", len(got), got)
	}
	a := got[0]
	checks := map[string][2]string{
		"MitgliedsNr":     {a.MitgliedsNr, "TE000001"},
		"Name1":           {a.Name1, "Max"},
		"Name2":           {a.Name2, "Muster"},
		"Titel":           {a.Titel, "DI"},
		"Email":           {a.Email, "max@example.at"},
		"Telefon":         {a.Telefon, "+43 660 0000000"},
		"IBAN":            {a.IBAN, "AT00 0000 0000 0000 0000"},
		"Kontoinhaber":    {a.Kontoinhaber, "Maria Muster"},
		"Bankname":        {a.Bankname, "Testbank"},
		"SepaMandatDatum": {a.SepaMandatDatum, "2025-02-01"},
		"BeitrittsDatum":  {a.BeitrittsDatum, "2025-01-01"},
		"BusinessRole":    {a.BusinessRole, "privat"},
		"Strasse":         {a.Strasse, "Hauptstraße 1/2"},
		"Plz":             {a.Plz, "8020"},
		"Ort":             {a.Ort, "Graz"},
		"Zaehlpunkt":      {a.Zaehlpunkt, "AT0000000000000000000000000000001"},
		"Status":          {a.Zaehlpunktstatus, "ACTIVATED"},
		"Energierichtung": {a.Energierichtung, "CONSUMPTION"},
		"RegistriertSeit": {a.RegistriertSeit, "2026-06-09"},
		"MPStrasse":       {a.MPStrasse, "Feldweg 7"},
		"MPPlz":           {a.MPPlz, "8051"},
		"MPOrt":           {a.MPOrt, "Graz-Gösting"},
		"MPUmspannwerk":   {a.MPUmspannwerk, "0TEST1-00001z"},
		"MPAnlagenname":   {a.MPAnlagenname, "Dach West"},
	}
	for k, v := range checks {
		if v[0] != v[1] {
			t.Errorf("%s = %q, want %q", k, v[0], v[1])
		}
	}
	if a.ZugeteilteMenugePct != 60 {
		t.Errorf("Teilnahmefaktor = %v, want 60", a.ZugeteilteMenugePct)
	}
	if a.MPNotiz != "" {
		t.Errorf("Notiz ohne Zähler/WR: %q", a.MPNotiz)
	}
	if want := "Zählernummer (eegfaktura): 01/24 - ZAEH0001; Wechselrichter (eegfaktura): WR000001, WR000002"; got[1].MPNotiz != want {
		t.Errorf("Notiz = %q, want %q", got[1].MPNotiz, want)
	}
	// ohne "aktiviert" gilt "registriert"
	if got[1].RegistriertSeit != "2025-03-01" || got[1].ZugeteilteMenugePct != 100 || got[1].Energierichtung != "GENERATION" {
		t.Errorf("zweiter Zählpunkt: %+v", got[1])
	}
	// Deaktivierung in der Zukunft: bleibt; Rolle Unternehmen
	if got[2].Zaehlpunkt != "AT0000000000000000000000000000007" || got[2].BusinessRole != "unternehmen" || got[2].ZugeteilteMenugePct != 5 {
		t.Errorf("dritter Zählpunkt: %+v", got[2])
	}
}

func TestEegfaktura_Helpers(t *testing.T) {
	for in, want := range map[string]float64{"60 %": 60, "60,5%": 60.5, "100": 100, "": 0} {
		if got := parsePercent(in); got != want {
			t.Errorf("parsePercent(%q) = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[string]string{"Privat": "privat", "Kleinunternehmer": "kleinunternehmer",
		"Landwirt (pauschaliert)": "landwirt_pauschaliert", "Verein": "verein", "Unternehmen": "unternehmen", "Gemeinde": ""} {
		if got := eegfakturaRolle(in); got != want {
			t.Errorf("eegfakturaRolle(%q) = %q, want %q", in, got, want)
		}
	}
	if isoDate("11.8.2026") != "2026-08-11" || isoDate("2026-08-11") != "2026-08-11" || isoDate("x") != "" {
		t.Error("isoDate")
	}
}

// Ganze Datei: zwei Blätter wie im Export (Gemeinschaft + "Mitglieder"), Erkennung über ParseStammdaten.
func TestParseStammdaten_Eegfaktura(t *testing.T) {
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "TE100001")
	if _, err := f.NewSheet("Mitglieder"); err != nil {
		t.Fatal(err)
	}
	f.SetSheetRow("TE100001", "A1", &[]any{"EEG"})
	f.SetSheetRow("TE100001", "A2", &[]any{"Kurzname", "Bezeichnung", "Gemeinschafts-ID", "Ponton"})
	rows := [][]string{eegfakturaHeader,
		eegfakturaRow("TE000001", "AT0000000000000000000000000000001", "ACTIVE", "CONSUMPTION", "60 %", "2026-06-09", "2999-12-31", "Privat")}
	for r, row := range rows {
		vals := make([]any, len(row))
		for i, v := range row {
			vals[i] = v
		}
		cell, _ := excelize.CoordinatesToCellName(1, r+1)
		if err := f.SetSheetRow("Mitglieder", cell, &vals); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "TE100001-EEG-Masterdata-20261202.xlsx")
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	got, err := ParseStammdaten(path)
	if err != nil {
		t.Fatalf("ParseStammdaten: %v", err)
	}
	if len(got) != 1 || got[0].Zaehlpunkt != "AT0000000000000000000000000000001" || got[0].ZugeteilteMenugePct != 60 {
		t.Fatalf("got %+v", got)
	}
}

// Echte Excel-Datumszellen und ein leerer Teilnahmefaktor.
func TestParseStammdaten_EegfakturaDateCells(t *testing.T) {
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Mitglieder")
	row := eegfakturaRow("TE000001", "AT0000000000000000000000000000001", "ACTIVE", "CONSUMPTION", "", "", "", "Privat")
	vals := make([]any, len(row))
	for i, v := range row {
		vals[i] = v
		if d, err := time.Parse("2006-01-02", v); err == nil {
			vals[i] = d
		}
	}
	vals[38] = time.Date(2026, 6, 9, 0, 0, 0, 0, time.UTC) // aktiviert
	f.SetSheetRow("Mitglieder", "A1", &eegfakturaHeader)
	if err := f.SetSheetRow("Mitglieder", "A2", &vals); err != nil {
		t.Fatal(err)
	}
	gone := append([]any(nil), vals...)
	gone[26], gone[39] = "AT0000000000000000000000000000002", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC) // deaktiviert
	f.SetSheetRow("Mitglieder", "A3", &gone)
	path := filepath.Join(t.TempDir(), "d.xlsx")
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	got, err := ParseStammdaten(path)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v err %v", got, err)
	}
	r := got[0]
	if r.BeitrittsDatum != "2025-01-01" || r.SepaMandatDatum != "2025-02-01" || r.RegistriertSeit != "2026-06-09" || r.ParticipationFactor != 100 {
		t.Errorf("beitritt=%q mandat=%q seit=%q faktor=%v", r.BeitrittsDatum, r.SepaMandatDatum, r.RegistriertSeit, r.ParticipationFactor)
	}
}
