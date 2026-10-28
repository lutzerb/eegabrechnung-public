package domain

// Now-Cast-Stammdaten (Datenvertrag mit einem Now-Cast-Dienst, Teil 1): der
// Wetterstandort der EEG und die Anlagendaten je Zählpunkt, aus denen sich die
// installierte Leistung der EEG je Tag ergibt.

import (
	"errors"
	"math"
	"time"
)

// Standort ist der Wetterstandort einer EEG. Beide nil = nicht gesetzt.
type Standort struct {
	Lat *float64 `json:"wetter_lat"`
	Lon *float64 `json:"wetter_lon"`
}

// ErrStandort meldet einen unvollständigen oder unmöglichen Wetterstandort.
var ErrStandort = errors.New("wetter_lat und wetter_lon: beide leer oder Breite -90..90 und Länge -180..180")

// Normalize prüft den Standort und rundet ihn auf zwei Nachkommastellen (etwa
// 1 km). Die Rundung ist Absicht: Gespeichert wird ein Ort auf Gemeindeebene,
// nie die Adresse eines Mitglieds, auch wenn jemand eine genaue Koordinate
// einträgt.
func (s Standort) Normalize() (Standort, error) {
	if s.Lat == nil && s.Lon == nil {
		return s, nil
	}
	if s.Lat == nil || s.Lon == nil || math.IsNaN(*s.Lat) || math.IsNaN(*s.Lon) ||
		*s.Lat < -90 || *s.Lat > 90 || *s.Lon < -180 || *s.Lon > 180 {
		return Standort{}, ErrStandort
	}
	lat, lon := round2(*s.Lat), round2(*s.Lon)
	return Standort{Lat: &lat, Lon: &lon}, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Anlage sind die Anlagendaten eines Zählpunkts. nil = unbekannt, 0 = keine.
type Anlage struct {
	PvKwp       *float64 `json:"pv_kwp"`
	SpeicherKwh *float64 `json:"speicher_kwh"`
}

// MaxAnlageWert begrenzt Tippfehler (100 MWp bzw. 100 MWh je Zählpunkt).
const MaxAnlageWert = 100000

// ErrAnlage meldet unmögliche Anlagendaten.
var ErrAnlage = errors.New("pv_kwp und speicher_kwh: leer oder 0 bis 100000")

// Validate prüft die Anlagendaten.
func (a Anlage) Validate() error {
	for _, v := range []*float64{a.PvKwp, a.SpeicherKwh} {
		if v != nil && (math.IsNaN(*v) || *v < 0 || *v > MaxAnlageWert) {
			return ErrAnlage
		}
	}
	return nil
}

// AnlagenPeriode ist eine Anmeldeperiode eines Erzeugungszählpunkts mit seinen
// Anlagendaten. Von und Bis sind Kalendertage (Bis einschließlich, nil = offen),
// wie registriert_seit und abgemeldet_am.
type AnlagenPeriode struct {
	Zaehlpunkt     string
	Von            time.Time
	Bis            *time.Time
	GenerationType *string
	Anlage
}

// KapazitaetTag fasst die Anlagen einer EEG an einem Kalendertag zusammen.
type KapazitaetTag struct {
	Tag           string  `json:"tag"`            // YYYY-MM-DD
	PvKwp         float64 `json:"pv_kwp"`         // Summe der bekannten kWp
	PvZaehlpunkte int     `json:"pv_zaehlpunkte"` // angemeldete PV-Erzeugungszählpunkte
	OhneKwp       int     `json:"ohne_kwp"`       // davon ohne kWp-Angabe
	Speicher      int     `json:"speicher"`       // Zählpunkte mit Speicher > 0
	SpeicherKwh   float64 `json:"speicher_kwh"`
}

// KapazitaetJeTag rechnet für jeden Kalendertag von from bis to (einschließlich)
// die Anlagen der angemeldeten Erzeugungszählpunkte zusammen. Als PV zählt ein
// Zählpunkt mit Erzeugungsart PV oder ohne Angabe; Wind und Wasser zählen nur
// beim Speicher. Überlappen sich Perioden desselben Zählpunkts, zählt er einmal.
func KapazitaetJeTag(perioden []AnlagenPeriode, from, to time.Time) []KapazitaetTag {
	from, to = dayOf(from), dayOf(to)
	var out []KapazitaetTag
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		tag := KapazitaetTag{Tag: d.Format("2006-01-02")}
		gesehen := map[string]bool{}
		for _, p := range perioden {
			if gesehen[p.Zaehlpunkt] || dayOf(p.Von).After(d) || (p.Bis != nil && dayOf(*p.Bis).Before(d)) {
				continue
			}
			gesehen[p.Zaehlpunkt] = true
			if p.GenerationType == nil || *p.GenerationType == "" || *p.GenerationType == "PV" {
				tag.PvZaehlpunkte++
				if p.PvKwp == nil {
					tag.OhneKwp++
				} else {
					tag.PvKwp += *p.PvKwp
				}
			}
			if p.SpeicherKwh != nil && *p.SpeicherKwh > 0 {
				tag.Speicher++
				tag.SpeicherKwh += *p.SpeicherKwh
			}
		}
		tag.PvKwp = round2(tag.PvKwp)
		tag.SpeicherKwh = round2(tag.SpeicherKwh)
		out = append(out, tag)
	}
	return out
}

func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
