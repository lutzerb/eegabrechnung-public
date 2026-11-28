package importer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

const (
	hdrTotalGen = "Gesamte gemeinschaftliche Erzeugung [KWH]"
	hdrRest     = "Restüberschuss bei EG und je ZP [KWH]"
	hdrGUe      = "Gesamt/Überschusserzeugung, Gemeinschaftsüberschuss [KWH]"
)

// writeGenerationSheet builds a minimal Energiedaten workbook with one generation meter.
// codes/values are the metercode headers and the values of the single data row (after the
// total column, which is always 1.0 kWh).
func writeGenerationSheet(t *testing.T, codes []string, values []float64) string {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", "Energiedaten"); err != nil {
		t.Fatal(err)
	}
	meterRow := []interface{}{"MeteringpointID"}
	dirRow := []interface{}{"Energy direction"}
	codeRow := []interface{}{"Metercode", hdrTotalGen}
	dataRow := []interface{}{"01.01.2026 12:00:00", 1.0}
	for range append([]string{hdrTotalGen}, codes...) {
		meterRow = append(meterRow, "AT0000000000000000000000000000001")
		dirRow = append(dirRow, "GENERATION")
	}
	for i, c := range codes {
		codeRow = append(codeRow, c)
		dataRow = append(dataRow, values[i])
	}
	for i, row := range [][]interface{}{meterRow, dirRow, codeRow, dataRow} {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow("Energiedaten", cell, &row); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "energiedaten.xlsx")
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func parseSingleCommunity(t *testing.T, path string) float64 {
	t.Helper()
	rows, err := ParseEnergieDaten(path)
	if err != nil {
		t.Fatalf("ParseEnergieDaten: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if abs(rows[0].WhTotal-1.0) > 1e-9 {
		t.Fatalf("wh_total = %v, want 1.0", rows[0].WhTotal)
	}
	return rows[0].WhCommunity
}

// The older export names the grid export "Gemeinschaftsüberschuss"; it must give exactly
// the same result as the same values under "Restüberschuss bei EG und je ZP".
func TestParseEnergieDaten_SurplusColumnNames_SameResult(t *testing.T) {
	rest := parseSingleCommunity(t, writeGenerationSheet(t, []string{hdrRest}, []float64{0.25}))
	gue := parseSingleCommunity(t, writeGenerationSheet(t, []string{hdrGUe}, []float64{0.25}))
	if abs(rest-0.75) > 1e-9 {
		t.Errorf("Restüberschuss: wh_community = %v, want 0.75", rest)
	}
	if rest != gue {
		t.Errorf("Gemeinschaftsüberschuss gives %v, Restüberschuss gives %v — must be identical", gue, rest)
	}
}

// Newer exports carry BOTH columns and leave "Gemeinschaftsüberschuss" empty/0; there
// "Restüberschuss" must win, regardless of column order.
func TestParseEnergieDaten_SurplusColumnNames_RestWinsWhenBothPresent(t *testing.T) {
	got := parseSingleCommunity(t, writeGenerationSheet(t, []string{hdrGUe, hdrRest}, []float64{0, 0.25}))
	if abs(got-0.75) > 1e-9 {
		t.Errorf("wh_community = %v, want 0.75 (from Restüberschuss, not from the empty Gemeinschaftsüberschuss)", got)
	}
}

// Format A fixture (older export): its generation meter only has "Gemeinschaftsüberschuss".
// Before, wh_community was always 0 for it; now it is total − surplus.
func TestParseEnergieDaten_FormatA_GenerationCommunity(t *testing.T) {
	rows, err := ParseEnergieDaten(fixtureFormatA)
	if err != nil {
		t.Fatalf("ParseEnergieDaten (Format A) failed: %v", err)
	}
	// From inspection: 01.01.2023 09:45 → Gesamte gemeinschaftliche Erzeugung 0.605,
	// Gemeinschaftsüberschuss 0.412 → community share 0.193.
	target := time.Date(2023, 1, 1, 9, 45, 0, 0, time.UTC)
	const meter = "AT0099990000000000000000030020109"
	for _, r := range rows {
		if r.MeterID == meter && r.Ts.Equal(target) {
			if abs(r.WhTotal-0.605) > 1e-4 {
				t.Errorf("wh_total = %v, want 0.605", r.WhTotal)
			}
			if abs(r.WhCommunity-0.193) > 1e-4 {
				t.Errorf("wh_community = %v, want 0.193 (0.605 − 0.412)", r.WhCommunity)
			}
			return
		}
	}
	t.Fatalf("row not found for meter %q at %v", meter, target)
}

// Format B fixture (newer export, both columns): result must stay as before, i.e.
// community = total − Restüberschuss. Sum for one generation meter over the month.
func TestParseEnergieDaten_FormatB_GenerationCommunityUnchanged(t *testing.T) {
	rows, err := ParseEnergieDaten(fixtureFormatB)
	if err != nil {
		t.Fatalf("ParseEnergieDaten (Format B) failed: %v", err)
	}
	const meter = "AT0020000000000000000000100383768"
	var sum, total float64
	for _, r := range rows {
		if r.MeterID == meter {
			sum += r.WhCommunity
			total += r.WhTotal
		}
	}
	// Reference computed independently from the fixture: Σ max(total − Restüberschuss, 0).
	if abs(sum-92.1119) > 0.5 {
		t.Errorf("community sum for %s = %.4f, want ≈ 92.1119", meter, sum)
	}
	// Had the (empty) Gemeinschaftsüberschuss column been used, community would equal total.
	if total-sum < 100 {
		t.Errorf("community (%.1f) is close to total (%.1f): wrong surplus column used", sum, total)
	}
}
