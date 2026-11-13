package serviceapi

import (
	"testing"
	"time"
)

func vienna(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, viennaLoc())
}

func f64(v float64) *float64 { return &v }

func TestValidatePlanMonthlyOK(t *testing.T) {
	in := TariffPlanUpsert{Name: " Basis ", Granularitaet: "monthly", Preise: []TariffPrice{
		{GueltigAb: vienna(2026, 1, 1, 0, 0), GueltigBis: vienna(2026, 2, 1, 0, 0), ArbeitspreisCtKwh: 12.5, EinspeiseverguetungCtKwh: 7},
		{GueltigAb: vienna(2026, 2, 1, 0, 0), GueltigBis: vienna(2026, 3, 1, 0, 0), ArbeitspreisCtKwh: 13},
	}}
	s, entries, errs := validatePlan(in, false)
	if len(errs) > 0 || s.Name != "Basis" || len(entries) != 2 {
		t.Fatalf("%v %+v", errs, s)
	}
	// Sommerzeit: 1. Mai Wiener Mitternacht ist 22:00 UTC am Vortag und muss akzeptiert werden
	in = TariffPlanUpsert{Name: "x", Preise: []TariffPrice{{GueltigAb: vienna(2026, 5, 1, 0, 0), GueltigBis: vienna(2026, 6, 1, 0, 0)}}}
	if _, _, errs := validatePlan(in, false); len(errs) > 0 {
		t.Fatalf("DST month boundary rejected: %v", errs)
	}
}

func TestValidatePlanRejectsUTCMidnight(t *testing.T) {
	// Kalender-Mitternacht in UTC statt Wiener Mitternacht (der Fehler aus Migration 118)
	in := TariffPlanUpsert{Name: "x", Granularitaet: "monthly", Preise: []TariffPrice{
		{GueltigAb: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), GueltigBis: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}}}
	_, _, errs := validatePlan(in, false)
	if got := errFields(errs); got != "preise[0].gueltig_ab,preise[0].gueltig_bis" {
		t.Fatalf("expected both boundaries rejected, got %q", got)
	}
}

func TestValidatePlanOverlapAndOrder(t *testing.T) {
	in := TariffPlanUpsert{Name: "x", Granularitaet: "daily", Preise: []TariffPrice{
		{GueltigAb: vienna(2026, 1, 2, 0, 0), GueltigBis: vienna(2026, 1, 4, 0, 0)},
		{GueltigAb: vienna(2026, 1, 1, 0, 0), GueltigBis: vienna(2026, 1, 3, 0, 0)},
	}}
	if _, _, errs := validatePlan(in, false); errFields(errs) != "preise" {
		t.Fatalf("overlap not detected: %v", errs)
	}
	in.Preise = []TariffPrice{ // unsortiert, aber lückenlos → ok und sortiert
		{GueltigAb: vienna(2026, 1, 2, 0, 0), GueltigBis: vienna(2026, 1, 3, 0, 0)},
		{GueltigAb: vienna(2026, 1, 1, 0, 0), GueltigBis: vienna(2026, 1, 2, 0, 0)},
	}
	_, entries, errs := validatePlan(in, false)
	if len(errs) > 0 || !entries[0].ValidFrom.Before(entries[1].ValidFrom) {
		t.Fatalf("%v", errs)
	}
}

func TestValidatePlanRules(t *testing.T) {
	cases := []struct {
		name       string
		in         TariffPlanUpsert
		individual bool
		want       string
	}{
		{"name required", TariffPlanUpsert{}, false, "name"},
		{"bad granularity", TariffPlanUpsert{Name: "x", Granularitaet: "weekly"}, false, "granularitaet"},
		{"standard with overrides", TariffPlanUpsert{Name: "x", IstStandard: true, TariffOverrides: TariffOverrides{FixgebuehrEur: f64(1)}}, false, "ist_standard"},
		{"standard inactive", TariffPlanUpsert{Name: "x", IstStandard: true, Aktiv: boolPtr(false)}, false, "aktiv"},
		{"individual standard", TariffPlanUpsert{Name: "x", IstStandard: true}, true, "ist_standard"},
		{"negative override", TariffPlanUpsert{Name: "x", TariffOverrides: TariffOverrides{FixgebuehrEur: f64(-1)}}, false, "fixgebuehr_eur"},
		{"discount >100", TariffPlanUpsert{Name: "x", TariffOverrides: TariffOverrides{RabattPct: f64(101)}}, false, "rabatt_pct"},
		{"zero override is fine", TariffPlanUpsert{Name: "x", TariffOverrides: TariffOverrides{FixgebuehrEur: f64(0)}}, false, ""},
		{"end before start", TariffPlanUpsert{Name: "x", Granularitaet: "daily", Preise: []TariffPrice{{GueltigAb: vienna(2026, 1, 2, 0, 0), GueltigBis: vienna(2026, 1, 1, 0, 0)}}}, false, "preise[0].gueltig_bis"},
		{"negative price", TariffPlanUpsert{Name: "x", Granularitaet: "daily", Preise: []TariffPrice{{GueltigAb: vienna(2026, 1, 1, 0, 0), GueltigBis: vienna(2026, 1, 2, 0, 0), ArbeitspreisCtKwh: -1}}}, false, "preise[0].arbeitspreis_ct_kwh"},
		{"quarter hour misaligned", TariffPlanUpsert{Name: "x", Granularitaet: "quarter_hour", Preise: []TariffPrice{{GueltigAb: vienna(2026, 1, 1, 0, 7), GueltigBis: vienna(2026, 1, 1, 0, 15)}}}, false, "preise[0].gueltig_ab"},
		{"annual needs 1 Jan", TariffPlanUpsert{Name: "x", Granularitaet: "annual", Preise: []TariffPrice{{GueltigAb: vienna(2026, 2, 1, 0, 0), GueltigBis: vienna(2027, 1, 1, 0, 0)}}}, false, "preise[0].gueltig_ab"},
	}
	for _, c := range cases {
		_, _, errs := validatePlan(c.in, c.individual)
		if got := errFields(errs); got != c.want {
			t.Errorf("%s: %q, want %q (%v)", c.name, got, c.want, errs)
		}
	}
}

func boolPtr(b bool) *bool { return &b }
