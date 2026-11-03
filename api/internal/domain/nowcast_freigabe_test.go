package domain

import (
	"testing"
	"time"
)

func TestPruefeRichtung(t *testing.T) {
	cases := []struct {
		name       string
		kwh        []float64
		mitglieder int
		maxAnteil  float64
		erfuellt   bool
	}{
		{"leer", nil, 0, 0, false},
		{"nur Nullen", []float64{0, 0, 0, 0, 0}, 0, 0, false},
		{"fünf gleich", []float64{10, 10, 10, 10, 10}, 5, 0.2, true},
		{"vier reichen nicht", []float64{10, 10, 10, 10, 0}, 4, 0.25, false},
		{"genau 50 % erlaubt", []float64{40, 10, 10, 10, 10}, 5, 0.5, true},
		{"über 50 % nicht", []float64{41, 10, 10, 10, 10}, 5, 0.5062, false},
		{"eine Anlage", []float64{500}, 1, 1, false},
	}
	for _, c := range cases {
		g := PruefeRichtung(c.kwh)
		if g.Mitglieder != c.mitglieder || g.MaxAnteil != c.maxAnteil || g.Erfuellt != c.erfuellt {
			t.Errorf("%s: got %+v, want mitglieder=%d max=%v erfuellt=%v", c.name, g, c.mitglieder, c.maxAnteil, c.erfuellt)
		}
	}
}

func TestPruefeMindestgroesse(t *testing.T) {
	von := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	bis := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	fuenf := []float64{1, 1, 1, 1, 1}
	m := PruefeMindestgroesse(von, bis, fuenf, fuenf)
	if !m.Erfuellt || m.Von != "2026-09-28" || m.Bis != "2026-10-27" || m.MindestMitglieder != 5 || m.MaxAnteilGrenze != 0.5 {
		t.Fatalf("beide Richtungen erfüllt: %+v", m)
	}
	if PruefeMindestgroesse(von, bis, fuenf, []float64{3}).Erfuellt {
		t.Fatal("eine Erzeugungsanlage darf nicht reichen")
	}
}

func TestLaufendeFreigabeUndUebermittlung(t *testing.T) {
	ende := time.Now()
	grund := "widerruf"
	alle := []NowcastFreigabe{
		{Art: "freigabe", Fassung: "1.0", EndeAm: &ende, EndeGrund: &grund},
		{Art: "freigabe", Fassung: "1.0"},
		{Art: "avv", Fassung: "1.0", EndeAm: &ende, EndeGrund: &grund},
	}
	if f := LaufendeFreigabe(alle, "freigabe"); f == nil || !f.Laufend() {
		t.Fatal("laufende Freigabe nicht gefunden")
	}
	if LaufendeFreigabe(alle, "avv") != nil {
		t.Fatal("widerrufener AV-Vertrag darf nicht laufen")
	}
	if !UebermittlungErlaubt(true, false, true, true) {
		t.Fatal("Freigabe + Mindestgröße + Standort genügt")
	}
	if UebermittlungErlaubt(true, false, false, true) {
		t.Fatal("unter der Mindestgröße braucht es den AV-Vertrag")
	}
	if !UebermittlungErlaubt(true, true, false, true) {
		t.Fatal("AV-Vertrag ersetzt die Mindestgröße")
	}
	if UebermittlungErlaubt(true, true, true, false) || UebermittlungErlaubt(false, true, true, true) {
		t.Fatal("ohne Standort oder Freigabe keine Übermittlung")
	}
}
