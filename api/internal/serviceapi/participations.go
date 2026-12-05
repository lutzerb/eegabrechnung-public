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
// (Mehrfachteilnahme). quelle "eintrag" = Datensatz in eeg_meter_participations; "standard" = für diesen
// Teil der Registrierung ist kein Datensatz erfasst, es wird 100 % angenommen.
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
// Datensatz (je Zeitraum der Registrierung) mit dem Standard 100 % und filtert optional nach Zählpunkt und Stichtag (Wiener Kalendertag).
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
	covered := map[uuid.UUID][]zeitraum{}
	for _, p := range ps {
		mp, ok := byID[p.MeterPointID]
		if !ok {
			continue
		}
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
		z := zeitraum{von: from}
		if until != nil {
			z.bis = *until
		}
		covered[mp.ID] = append(covered[mp.ID], z)
		if !inRange(&from, until) {
			continue
		}
		out = append(out, participationOut{Zaehlpunkt: mp.Zaehlpunkt, Energierichtung: mp.Energierichtung,
			Teilnahmefaktor: p.ParticipationFactor, ShareType: p.ShareType, GueltigAb: &from, GueltigBis: until, Quelle: "eintrag"})
	}
	// Standard 100 % für die Teile der Registrierung ohne Eintrag. Zählpunkte ohne
	// registriert_seit waren nie angemeldet und bekommen keinen Standardwert.
	for _, mp := range mps {
		if mp.RegistriertSeit == nil || (zaehlpunkt != "" && mp.Zaehlpunkt != zaehlpunkt) {
			continue
		}
		reg := zeitraum{von: kalendertag(*mp.RegistriertSeit)}
		if mp.AbgemeldetAm != nil {
			reg.bis = kalendertag(*mp.AbgemeldetAm)
		}
		for _, l := range luecken(reg, covered[mp.ID]) {
			from := l.von
			var until *string
			if l.bis != "" {
				u := l.bis
				until = &u
			}
			if !inRange(&from, until) {
				continue
			}
			out = append(out, participationOut{Zaehlpunkt: mp.Zaehlpunkt, Energierichtung: mp.Energierichtung,
				Teilnahmefaktor: 100, GueltigAb: &from, GueltigBis: until, Quelle: "standard"})
		}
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

// zeitraum ist ein Bereich von Kalendertagen (YYYY-MM-DD, beide einschließlich); bis "" = offen.
type zeitraum struct{ von, bis string }

// luecken liefert die Teile von ganz, die von keinem der belegten Zeiträume abgedeckt sind.
func luecken(ganz zeitraum, belegt []zeitraum) []zeitraum {
	tag := func(s string, n int) string {
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return s
		}
		return t.AddDate(0, 0, n).Format("2006-01-02")
	}
	sorted := append([]zeitraum(nil), belegt...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].von < sorted[j].von })
	var out []zeitraum
	start := ganz.von
	for _, b := range sorted {
		if ganz.bis != "" && b.von > ganz.bis {
			break
		}
		if b.von > start {
			out = append(out, zeitraum{start, tag(b.von, -1)})
		}
		if b.bis == "" {
			return out
		}
		if next := tag(b.bis, 1); next > start {
			start = next
		}
	}
	if ganz.bis == "" || start <= ganz.bis {
		out = append(out, zeitraum{start, ganz.bis})
	}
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
