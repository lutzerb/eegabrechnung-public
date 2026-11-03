package domain

// Now-Cast-Freigabe (Datenvertrag mit einem Now-Cast-Dienst, Teil 2): ob die
// Summenwerte einer EEG groß genug sind, um ohne AV-Vertrag weitergegeben zu
// werden, und welche Texte die EEG angenommen hat.

import (
	"time"

	"github.com/google/uuid"
)

// Mindestgröße einer EEG für die Weitergabe von Summenwerten ohne AV-Vertrag:
// je Richtung mindestens MindestMitglieder Mitglieder mit Energie im Zeitraum, und
// kein Mitglied trägt mehr als MaxAnteil der Summe dieser Richtung bei.
const (
	MindestMitglieder  = 5
	MaxAnteil          = 0.5
	MindestgroesseTage = 30
)

// RichtungsGroesse beschreibt eine Richtung (Bezug oder Einspeisung) im Zeitraum.
type RichtungsGroesse struct {
	Mitglieder int     `json:"mitglieder"` // Mitglieder mit Energie > 0
	SummeKwh   float64 `json:"summe_kwh"`
	MaxAnteil  float64 `json:"max_anteil"` // größter Anteil eines Mitglieds, 0..1
	Erfuellt   bool    `json:"erfuellt"`
}

// Mindestgroesse ist das Ergebnis der Prüfung über einen Zeitraum.
type Mindestgroesse struct {
	Von               string           `json:"von"` // YYYY-MM-DD, einschließlich
	Bis               string           `json:"bis"` // YYYY-MM-DD, einschließlich
	Bezug             RichtungsGroesse `json:"bezug"`
	Einspeisung       RichtungsGroesse `json:"einspeisung"`
	MindestMitglieder int              `json:"mindest_mitglieder"`
	MaxAnteilGrenze   float64          `json:"max_anteil_grenze"`
	Erfuellt          bool             `json:"erfuellt"`
}

// PruefeRichtung bewertet die Energie je Mitglied einer Richtung.
func PruefeRichtung(kwhJeMitglied []float64) RichtungsGroesse {
	var g RichtungsGroesse
	var max float64
	for _, v := range kwhJeMitglied {
		if v <= 0 {
			continue
		}
		g.Mitglieder++
		g.SummeKwh += v
		if v > max {
			max = v
		}
	}
	if g.SummeKwh > 0 {
		g.MaxAnteil = max / g.SummeKwh
	}
	g.Erfuellt = g.Mitglieder >= MindestMitglieder && g.MaxAnteil <= MaxAnteil
	g.SummeKwh = round2(g.SummeKwh)
	g.MaxAnteil = float64(int64(g.MaxAnteil*10000+0.5)) / 10000
	return g
}

// PruefeMindestgroesse bewertet beide Richtungen; von und bis sind Kalendertage
// (beide einschließlich).
func PruefeMindestgroesse(von, bis time.Time, bezug, einspeisung []float64) Mindestgroesse {
	m := Mindestgroesse{
		Von:               von.Format("2006-01-02"),
		Bis:               bis.Format("2006-01-02"),
		Bezug:             PruefeRichtung(bezug),
		Einspeisung:       PruefeRichtung(einspeisung),
		MindestMitglieder: MindestMitglieder,
		MaxAnteilGrenze:   MaxAnteil,
	}
	m.Erfuellt = m.Bezug.Erfuellt && m.Einspeisung.Erfuellt
	return m
}

// NowcastFreigabe ist eine Annahme eines Texts (Freigabe oder AV-Vertrag).
type NowcastFreigabe struct {
	ID                 uuid.UUID  `json:"id"`
	Art                string     `json:"art"`
	Fassung            string     `json:"fassung"`
	Pruefsumme         string     `json:"pruefsumme"`
	EEGBezeichnung     string     `json:"eeg_bezeichnung"`
	AngenommenVon      *uuid.UUID `json:"angenommen_von,omitempty"`
	AngenommenName     string     `json:"angenommen_name"`
	AngenommenFunktion string     `json:"angenommen_funktion"`
	AngenommenAm       time.Time  `json:"angenommen_am"`
	EndeAm             *time.Time `json:"ende_am,omitempty"`
	EndeGrund          *string    `json:"ende_grund,omitempty"` // widerruf | neue_fassung
	EndeVon            *uuid.UUID `json:"ende_von,omitempty"`
	EndeName           *string    `json:"ende_name,omitempty"`
}

// Laufend: noch nicht widerrufen oder ersetzt.
func (f NowcastFreigabe) Laufend() bool { return f.EndeAm == nil }

// LaufendeFreigabe sucht die laufende Annahme dieser Art.
func LaufendeFreigabe(alle []NowcastFreigabe, art string) *NowcastFreigabe {
	for i := range alle {
		if alle[i].Art == art && alle[i].Laufend() {
			return &alle[i]
		}
	}
	return nil
}

// UebermittlungErlaubt sagt, ob die Summenwerte weitergegeben werden dürfen: die
// Freigabe gilt in der aktuellen Fassung, ein Wetterstandort ist gesetzt, und die
// EEG erfüllt die Mindestgröße oder hat den AV-Vertrag in der aktuellen Fassung
// angenommen.
func UebermittlungErlaubt(freigabeAktuell, avvAktuell, mindestgroesseErfuellt, standortGesetzt bool) bool {
	return freigabeAktuell && standortGesetzt && (mindestgroesseErfuellt || avvAktuell)
}
