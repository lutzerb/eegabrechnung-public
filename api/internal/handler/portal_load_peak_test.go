package handler

import (
	"testing"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func TestLoadPeakMonthStarts(t *testing.T) {
	loc := loadPeakVienna()
	now := time.Date(2026, 10, 10, 13, 0, 0, 0, loc)
	s := loadPeakMonthStarts(now, loc, 12)
	if len(s) != 12 {
		t.Fatalf("len = %d", len(s))
	}
	if got := s[0].Format("2006-01-02 15:04 MST"); got != "2025-11-01 00:00 CET" {
		t.Errorf("first = %s", got)
	}
	if got := s[11].Format("2006-01-02 15:04 MST"); got != "2026-10-01 00:00 CEST" {
		t.Errorf("last = %s", got)
	}
	// Kurz nach Mitternacht am Monatsersten zählt in Wien schon der neue Monat,
	// obwohl es in UTC noch der Vormonat ist.
	early := time.Date(2026, 9, 30, 22, 30, 0, 0, time.UTC)
	if got := loadPeakMonthStarts(early, loc, 1)[0].Format("2006-01"); got != "2026-10" {
		t.Errorf("month at 00:30 Vienna = %s", got)
	}
}

func TestLoadPeakExpectedSlots(t *testing.T) {
	loc := loadPeakVienna()
	cases := map[string]int{
		"2026-09": 30 * 96,
		"2026-10": 31*96 + 4, // Zeitumstellung 25.10.: eine Stunde mehr
		"2026-03": 31*96 - 4, // 29.03.: eine Stunde weniger
		"2026-02": 28 * 96,
	}
	for m, want := range cases {
		s, _ := time.ParseInLocation("2006-01", m, loc)
		if got := loadPeakExpectedSlots(s); got != want {
			t.Errorf("%s: %d, want %d", m, got, want)
		}
	}
}

func TestBuildLoadPeakMonths(t *testing.T) {
	loc := loadPeakVienna()
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, loc)
	starts := loadPeakMonthStarts(now, loc, 3) // Aug, Sep, Okt
	peakAt := time.Date(2026, 9, 13, 7, 45, 0, 0, time.UTC)
	rows := []repository.LoadPeakMonthRow{
		{Month: "2026-09", Slots: 2880, PeakKw: 10.8049, PeakAt: peakAt, QhOver: 2, DaysOver: 1},
		{Month: "2026-10", Slots: 900, PeakKw: 4.2, PeakAt: peakAt},
	}
	got := buildLoadPeakMonths(starts, rows, now)
	if len(got) != 3 {
		t.Fatalf("len = %d", len(got))
	}
	if got[0].Month != "2026-08" || got[0].PeakKw != nil || got[0].Complete {
		t.Errorf("Aug ohne Daten: %+v", got[0])
	}
	if got[1].PeakKw == nil || *got[1].PeakKw != 10.8 || !got[1].Complete || got[1].Current || got[1].QhOver != 2 {
		t.Errorf("Sep: %+v", got[1])
	}
	if !got[2].Current || got[2].Complete {
		t.Errorf("Okt laufend: %+v", got[2])
	}
	// Unter 90 % der Viertelstunden ist ein vergangener Monat unvollständig.
	rows[0].Slots = 2500
	if buildLoadPeakMonths(starts, rows, now)[1].Complete {
		t.Error("Sep mit 2500/2880 sollte unvollständig sein")
	}
}

func TestBuildLoadPeakDays(t *testing.T) {
	loc := loadPeakVienna()
	m, _ := time.ParseInLocation("2006-01", "2026-10", loc)
	r := func(utc string, kw float64) repository.LoadPeakReading {
		ts, _ := time.Parse(time.RFC3339, utc)
		return repository.LoadPeakReading{Ts: ts, Kw: kw}
	}
	days := buildLoadPeakDays(m, []repository.LoadPeakReading{
		r("2026-09-30T22:00:00Z", 1.5),  // 01.10. 00:00 Wien
		r("2026-10-13T07:45:00Z", 10.8), // 13.10. 09:45
		// Zeitumstellung 25.10.: 02:30 CEST und 02:30 CET landen im selben Platz.
		r("2026-10-25T00:30:00Z", 3.0),
		r("2026-10-25T01:30:00Z", 4.0),
		r("2026-10-31T23:00:00Z", 9.9), // 01.11. 00:00 Wien — gehört nicht mehr dazu
	}, loc)
	if len(days) != 31 {
		t.Fatalf("days = %d", len(days))
	}
	if v := days[0].Kw[0]; v == nil || *v != 1.5 {
		t.Errorf("01.10. 00:00 = %v", v)
	}
	if v := days[12].Kw[39]; v == nil || *v != 10.8 {
		t.Errorf("13.10. 09:45 = %v", v)
	}
	if v := days[24].Kw[10]; v == nil || *v != 4.0 {
		t.Errorf("25.10. 02:30 = %v, want 4.0 (höherer der beiden)", v)
	}
	if days[0].Kw[1] != nil {
		t.Error("fehlender Wert sollte null sein")
	}
	for _, d := range days {
		for _, v := range d.Kw {
			if v != nil && *v == 9.9 {
				t.Error("Wert vom 01.11. gelandet")
			}
		}
	}
}

func TestTopLoadPeaks(t *testing.T) {
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var rs []repository.LoadPeakReading
	for i, kw := range []float64{3, 9, 9, 12.345, 1, 7} {
		rs = append(rs, repository.LoadPeakReading{Ts: base.Add(time.Duration(i) * 15 * time.Minute), Kw: kw})
	}
	top := topLoadPeaks(rs, 3)
	if len(top) != 3 || top[0].Kw != 12.35 || top[1].Kw != 9 || !top[1].At.Before(top[2].At) {
		t.Errorf("top = %+v", top)
	}
	if rs[0].Kw != 3 {
		t.Error("Eingabe wurde umsortiert")
	}
}
