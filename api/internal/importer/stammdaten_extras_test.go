package importer

import (
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"
)

func writeStammdatenWithMember(t *testing.T, memberData, zpRow []any) string {
	t.Helper()
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Mitglieder")
	f.NewSheet("Zählpunkte")
	for sheet, rows := range map[string][][]any{
		"Mitglieder": {{"Mitglieds-Nr", "Name1"}, memberData},
		"Zählpunkte": {{"Mitglieds-Nr", "Zählpunkt"}, zpRow},
	} {
		for r, row := range rows {
			cell, _ := excelize.CoordinatesToCellName(1, r+1)
			if err := f.SetSheetRow(sheet, cell, &row); err != nil {
				t.Fatal(err)
			}
		}
	}
	path := filepath.Join(t.TempDir(), "stammdaten.xlsx")
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseStammdaten_ExtraColumns(t *testing.T) {
	path := writeStammdatenWithMember(t,
		[]any{"1", "Max", "Muster", "m@example.at", "", "privat", "Hauptstr. 1", "2700", "Wiener Neustadt", "", "ACTIVE",
			"DI (FH)", "+43 660 1", "Muster GmbH", "Raiffeisen", "2025-05-01", "2024-03-01"},
		[]any{"1", "AT0081000000000000000000000000001", "CONSUMPTION", "DYNAMIC", 100, "ACTIVATED", "2025-01-01",
			"", "", "", "Umspannwerk Nord", "PV Dach Süd"},
	)
	rows, err := ParseStammdaten(path)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	r := rows[0]
	if r.Titel != "DI (FH)" || r.Telefon != "+43 660 1" || r.Kontoinhaber != "Muster GmbH" ||
		r.Bankname != "Raiffeisen" || r.SepaMandatDatum != "2025-05-01" || r.BeitrittsDatum != "2024-03-01" {
		t.Errorf("member extras wrong: %+v", r)
	}
	if r.MPUmspannwerk != "Umspannwerk Nord" || r.MPAnlagenname != "PV Dach Süd" {
		t.Errorf("meter point extras wrong: %q %q", r.MPUmspannwerk, r.MPAnlagenname)
	}
}

func TestParseStammdaten_ExtraColumnsAbsent(t *testing.T) {
	path := writeStammdatenWithMember(t,
		[]any{"1", "Max", "Muster", "m@example.at", "", "privat", "Hauptstr. 1", "2700", "Wiener Neustadt", "", "ACTIVE"},
		[]any{"1", "AT0081000000000000000000000000001", "CONSUMPTION", "DYNAMIC", 100, "ACTIVATED", "2025-01-01"},
	)
	rows, err := ParseStammdaten(path)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	r := rows[0]
	if r.Titel != "" || r.Telefon != "" || r.Kontoinhaber != "" || r.Bankname != "" || r.SepaMandatDatum != "" || r.BeitrittsDatum != "" ||
		r.MPUmspannwerk != "" || r.MPAnlagenname != "" {
		t.Errorf("legacy file must yield empty extras: %+v", r)
	}
}
