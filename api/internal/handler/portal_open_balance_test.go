package handler

import (
	"testing"
	"time"
)

func TestOpenBalanceWindow(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		t.Fatal(err)
	}
	date := func(y int, m time.Month, d int) *time.Time { // DATE aus pgx: Mitternacht UTC
		v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		return &v
	}
	at := func(y int, m time.Month, d, hh, mm int) *time.Time {
		v := time.Date(y, m, d, hh, mm, 0, 0, loc)
		return &v
	}
	day := func(tm time.Time) string { return tm.In(loc).Format("2006-01-02 15:04:05") }

	cases := []struct {
		name                string
		billed, first, last *time.Time
		wantOK              bool
		wantStart, wantEnd  string
	}{
		{"nach Rechnung, letzter Wert 23:45", date(2026, 6, 30), at(2026, 3, 1, 0, 0), at(2026, 10, 4, 23, 45),
			true, "2026-07-01 00:00:00", "2026-10-04 23:59:59"},
		{"Intervallende-Konvention 00:00 des Folgetags", date(2026, 6, 30), nil, at(2026, 10, 5, 0, 0),
			true, "2026-07-01 00:00:00", "2026-10-04 23:59:59"},
		{"angebrochener Tag zählt nicht", date(2026, 6, 30), nil, at(2026, 10, 5, 12, 0),
			true, "2026-07-01 00:00:00", "2026-10-04 23:59:59"},
		{"ohne Rechnung ab erstem Messwert", nil, at(2026, 3, 15, 0, 0), at(2026, 4, 30, 23, 45),
			true, "2026-03-15 00:00:00", "2026-04-30 23:59:59"},
		{"Winterzeit-Tag", date(2026, 9, 30), nil, at(2026, 12, 31, 23, 45),
			true, "2026-10-01 00:00:00", "2026-12-31 23:59:59"},
		{"keine neuen Daten seit Rechnung", date(2026, 9, 30), nil, at(2026, 9, 30, 23, 45),
			false, "", ""},
		{"gar keine Daten", nil, nil, nil, false, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, e, ok := openBalanceWindow(c.billed, c.first, c.last, loc)
			if ok != c.wantOK {
				t.Fatalf("ok = %v, want %v", ok, c.wantOK)
			}
			if !ok {
				return
			}
			if got := day(s); got != c.wantStart {
				t.Errorf("start = %s, want %s", got, c.wantStart)
			}
			if got := day(e); got != c.wantEnd {
				t.Errorf("end = %s, want %s", got, c.wantEnd)
			}
		})
	}
}

func TestFullySettled(t *testing.T) {
	base := openBalanceResponse{Enabled: true, FinalSettlement: true}
	cases := []struct {
		name string
		mod  func(*openBalanceResponse)
		want bool
	}{
		{"aktiv", func(r *openBalanceResponse) { r.FinalSettlement = false }, false},
		{"Anzeige aus", func(r *openBalanceResponse) { r.Enabled = false }, false},
		{"noch offen", func(r *openBalanceResponse) {
			r.HasData = true
			r.ExitDate = "2026-10-05"
			r.LastInvoiceEnd = "2026-10-05"
		}, false},
		{"abgerechnet bis Austritt", func(r *openBalanceResponse) { r.ExitDate = "2026-10-05"; r.LastInvoiceEnd = "2026-10-05" }, true},
		{"abgerechnet über Austritt hinaus", func(r *openBalanceResponse) { r.ExitDate = "2026-10-05"; r.LastInvoiceEnd = "2026-10-31" }, true},
		{"Daten fehlen noch", func(r *openBalanceResponse) { r.ExitDate = "2026-10-05"; r.LastInvoiceEnd = "2026-09-30" }, false},
		{"nie abgerechnet", func(r *openBalanceResponse) { r.ExitDate = "2026-10-05" }, false},
		{"inaktiv ohne Datum", func(r *openBalanceResponse) {}, true},
	}
	for _, c := range cases {
		r := base
		c.mod(&r)
		if got := fullySettled(r); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
