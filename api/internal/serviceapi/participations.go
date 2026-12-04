package serviceapi

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// participationOut ist ein Teilnahmefaktor eines Zählpunkts an dieser Gemeinschaft für einen Zeitraum
// (Mehrfachteilnahme). quelle "eintrag" = Datensatz in eeg_meter_participations; "standard" = für den
// Zählpunkt ist kein Datensatz erfasst, es gilt der Standard von 100 % für die Dauer der Registrierung.
type participationOut struct {
	Zaehlpunkt      string  `json:"zaehlpunkt"`
	Energierichtung string  `json:"energierichtung"`
	Teilnahmefaktor float64 `json:"teilnahmefaktor"` // Prozent, 0 < f ≤ 100
	ShareType       string  `json:"share_type,omitempty"`
	GueltigAb       *string `json:"gueltig_ab"`
	GueltigBis      *string `json:"gueltig_bis"`
	Quelle          string  `json:"quelle"`
}

// buildParticipations ordnet die Teilnahme-Datensätze den Zählpunkten der EEG zu, ergänzt Zählpunkte ohne
// Datensatz mit dem Standard 100 % und filtert optional nach Zählpunkt und Stichtag (Wiener Kalendertag).
// Datensätze zu Zählpunkten, die nicht (mehr) zur EEG gehören, werden nicht ausgegeben.
func buildParticipations(mps []domain.MeterPoint, ps []domain.EEGMeterParticipation, zaehlpunkt string, stichtag *time.Time) []participationOut {
	byID := make(map[uuid.UUID]domain.MeterPoint, len(mps))
	for _, mp := range mps {
		byID[mp.ID] = mp
	}
	kalendertag := func(t time.Time) string { return t.In(viennaLoc()).Format("2006-01-02") }
	var at string
	if stichtag != nil {
		at = kalendertag(*stichtag)
	}
	inRange := func(from, until *string) bool {
		if at == "" {
			return true
		}
		return (from == nil || *from <= at) && (until == nil || *until >= at)
	}
	out := []participationOut{}
	has := map[uuid.UUID]bool{}
	for _, p := range ps {
		mp, ok := byID[p.MeterPointID]
		if !ok {
			continue
		}
		has[mp.ID] = true
		if zaehlpunkt != "" && mp.Zaehlpunkt != zaehlpunkt {
			continue
		}
		// valid_from/valid_until sind Kalendertage (date); als Datum ausgeben, nicht als Zeitpunkt.
		from := p.ValidFrom.Format("2006-01-02")
		var until *string
		if p.ValidUntil != nil {
			u := p.ValidUntil.Format("2006-01-02")
			until = &u
		}
		if !inRange(&from, until) {
			continue
		}
		out = append(out, participationOut{Zaehlpunkt: mp.Zaehlpunkt, Energierichtung: mp.Energierichtung,
			Teilnahmefaktor: p.ParticipationFactor, ShareType: p.ShareType, GueltigAb: &from, GueltigBis: until, Quelle: "eintrag"})
	}
	for _, mp := range mps {
		if has[mp.ID] || (zaehlpunkt != "" && mp.Zaehlpunkt != zaehlpunkt) {
			continue
		}
		var from, until *string
		if mp.RegistriertSeit != nil {
			f := kalendertag(*mp.RegistriertSeit)
			from = &f
		}
		if mp.AbgemeldetAm != nil {
			u := kalendertag(*mp.AbgemeldetAm)
			until = &u
		}
		if !inRange(from, until) {
			continue
		}
		out = append(out, participationOut{Zaehlpunkt: mp.Zaehlpunkt, Energierichtung: mp.Energierichtung,
			Teilnahmefaktor: 100, GueltigAb: from, GueltigBis: until, Quelle: "standard"})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Zaehlpunkt != out[j].Zaehlpunkt {
			return out[i].Zaehlpunkt < out[j].Zaehlpunkt
		}
		a, b := "", ""
		if out[i].GueltigAb != nil {
			a = *out[i].GueltigAb
		}
		if out[j].GueltigAb != nil {
			b = *out[j].GueltigAb
		}
		return a < b
	})
	return out
}

// getParticipations: GET /eegs/{eegId}/participations?zaehlpunkt=&stichtag=
// Liefert alle Einträge ohne Pagination (eine Gemeinschaft hat höchstens einige tausend Zählpunkte).
func (d *Deps) getParticipations(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	zp := strings.ToUpper(strings.TrimSpace(q.Get("zaehlpunkt")))
	if zp != "" && !zaehlpunktRe.MatchString(zp) {
		WriteValidation(w, r, []FieldError{{Field: "zaehlpunkt", Message: "AT + 31 Ziffern"}})
		return
	}
	var stichtag *time.Time
	if q.Get("stichtag") != "" {
		t, ok := parseDay(w, r, "stichtag")
		if !ok {
			return
		}
		stichtag = &t
	}
	mps, err := d.Master.MeterPoints.ListByEeg(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	ps, err := d.Master.Participations.ListByEEG(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	writeJSON(w, http.StatusOK, Page[participationOut]{Items: buildParticipations(mps, ps, zp, stichtag)})
}
