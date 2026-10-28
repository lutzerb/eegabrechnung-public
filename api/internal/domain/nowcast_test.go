package domain

import (
	"testing"
	"time"
)

func ncF(v float64) *float64 { return &v }
func ncS(v string) *string   { return &v }
func ncD(v string) time.Time {
	t, _ := time.Parse("2006-01-02", v)
	return t
}
func ncDP(v string) *time.Time { t := ncD(v); return &t }

func TestStandortNormalize(t *testing.T) {
	got, err := Standort{Lat: ncF(47.957421), Lon: ncF(16.214053)}.Normalize()
	if err != nil || *got.Lat != 47.96 || *got.Lon != 16.21 {
		t.Fatalf("auf zwei Nachkommastellen gerundet erwartet, got %v %v %v", got.Lat, got.Lon, err)
	}
	if got, err := (Standort{}).Normalize(); err != nil || got.Lat != nil || got.Lon != nil {
		t.Fatalf("leer bleibt leer, got %v %v", got, err)
	}
	for _, bad := range []Standort{{Lat: ncF(47.9)}, {Lon: ncF(16.2)}, {Lat: ncF(91), Lon: ncF(16)}, {Lat: ncF(47), Lon: ncF(-181)}} {
		if _, err := bad.Normalize(); err != ErrStandort {
			t.Errorf("%v: ErrStandort erwartet, got %v", bad, err)
		}
	}
}

func TestAnlageValidate(t *testing.T) {
	if err := (Anlage{PvKwp: ncF(9.8), SpeicherKwh: ncF(0)}).Validate(); err != nil {
		t.Errorf("gültig: %v", err)
	}
	if err := (Anlage{}).Validate(); err != nil {
		t.Errorf("unbekannt ist gültig: %v", err)
	}
	for _, bad := range []Anlage{{PvKwp: ncF(-1)}, {SpeicherKwh: ncF(MaxAnlageWert + 1)}} {
		if err := bad.Validate(); err != ErrAnlage {
			t.Errorf("%v: ErrAnlage erwartet, got %v", bad, err)
		}
	}
}

func TestKapazitaetJeTag(t *testing.T) {
	perioden := []AnlagenPeriode{
		// PV, angemeldet 02.09., abgemeldet am 03.09. (einschließlich letzter Tag)
		{Zaehlpunkt: "A", Von: ncD("2026-09-02"), Bis: ncDP("2026-09-03"), GenerationType: ncS("PV"), Anlage: Anlage{PvKwp: ncF(10)}},
		// PV ohne kWp-Angabe, mit Speicher, offen
		{Zaehlpunkt: "B", Von: ncD("2026-09-01"), Anlage: Anlage{SpeicherKwh: ncF(5)}},
		// Wind: zählt nicht als PV
		{Zaehlpunkt: "C", Von: ncD("2026-09-01"), GenerationType: ncS("Windkraft"), Anlage: Anlage{PvKwp: ncF(100)}},
		// zwei überlappende Perioden desselben Zählpunkts zählen einmal
		{Zaehlpunkt: "D", Von: ncD("2026-09-01"), GenerationType: ncS("PV"), Anlage: Anlage{PvKwp: ncF(4.5)}},
		{Zaehlpunkt: "D", Von: ncD("2026-09-01"), GenerationType: ncS("PV"), Anlage: Anlage{PvKwp: ncF(4.5)}},
	}

	got := KapazitaetJeTag(perioden, ncD("2026-09-01"), ncD("2026-09-04"))

	want := []KapazitaetTag{
		{Tag: "2026-09-01", PvKwp: 4.5, PvZaehlpunkte: 2, OhneKwp: 1, Speicher: 1, SpeicherKwh: 5},
		{Tag: "2026-09-02", PvKwp: 14.5, PvZaehlpunkte: 3, OhneKwp: 1, Speicher: 1, SpeicherKwh: 5},
		{Tag: "2026-09-03", PvKwp: 14.5, PvZaehlpunkte: 3, OhneKwp: 1, Speicher: 1, SpeicherKwh: 5},
		{Tag: "2026-09-04", PvKwp: 4.5, PvZaehlpunkte: 2, OhneKwp: 1, Speicher: 1, SpeicherKwh: 5},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d Tage, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Tag %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}
