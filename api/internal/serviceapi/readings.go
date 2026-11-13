package serviceapi

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	maxReadingsPerRequest = 20000
	maxKwhPerInterval     = 100000.0 // Plausibilitätsgrenze je 15-Minuten-Wert
	maxRejectExamples     = 20
	sourceAPI             = "api"
)

var readingQualities = []string{"L0", "L1", "L2", "L3"}

// ReadingIn ist ein Messwert (kWh je 15-Minuten-Intervall; zeitpunkt = Intervallbeginn).
// Welche Felder abrechnungsrelevant sind, hängt von der Richtung des Zählpunkts ab:
//
//	CONSUMPTION: eigendeckung_kwh (→ wh_self); reststrom_kwh nicht zulässig
//	GENERATION:  gemeinschaft_kwh (→ wh_community) und optional reststrom_kwh (→ wh_self)
type ReadingIn struct {
	Zaehlpunkt      string   `json:"zaehlpunkt"`
	Zeitpunkt       string   `json:"zeitpunkt"`
	GesamtKwh       *float64 `json:"gesamt_kwh"`
	EigendeckungKwh *float64 `json:"eigendeckung_kwh"`
	GemeinschaftKwh *float64 `json:"gemeinschaft_kwh"`
	ReststromKwh    *float64 `json:"reststrom_kwh"`
	Qualitaet       string   `json:"qualitaet"`
}

// ReadingsRequest ist der Body von POST /readings.
type ReadingsRequest struct {
	Mode     string      `json:"mode"`
	DryRun   bool        `json:"dry_run"`
	Partial  bool        `json:"partial"`
	Readings []ReadingIn `json:"readings"`
}

type rejectCounts struct {
	UnknownZaehlpunkt   int `json:"unknown_zaehlpunkt"`
	BeforeRegistration  int `json:"before_registration"`
	AfterDeregistration int `json:"after_deregistration"`
	InvalidTimestamp    int `json:"invalid_timestamp"`
	InvalidValue        int `json:"invalid_value"`
	Duplicate           int `json:"duplicate"`
}

func (c rejectCounts) total() int {
	return c.UnknownZaehlpunkt + c.BeforeRegistration + c.AfterDeregistration + c.InvalidTimestamp + c.InvalidValue + c.Duplicate
}

type rejectExample struct {
	Zaehlpunkt string `json:"zaehlpunkt"`
	Zeitpunkt  string `json:"zeitpunkt"`
	Grund      string `json:"grund"`
}

type readingsResult struct {
	Received  int             `json:"received"`
	Inserted  int             `json:"inserted"`
	Updated   int             `json:"updated"`
	Unchanged int             `json:"unchanged"`
	Skipped   int             `json:"skipped"`
	Rejected  rejectCounts    `json:"rejected"`
	Examples  []rejectExample `json:"examples"`
	Period    *struct {
		Von time.Time `json:"von"`
		Bis time.Time `json:"bis"`
	} `json:"affected_period,omitempty"`
	DryRun bool `json:"dry_run,omitempty"`
}

// window ist der Gültigkeitszeitraum einer Zählpunkt-Zeile [start, end) (end nil = offen).
type window struct {
	id         uuid.UUID
	direction  string
	start, end *time.Time
}

func viennaMidnight(t time.Time, plusDays int) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day()+plusDays, 0, 0, 0, 0, viennaLoc())
}

// buildWindows gruppiert die Zählpunkt-Zeilen je Zählpunkt-Nummer. registriert_seit ist der erste, abgemeldet_am
// der letzte aktive Tag (inklusive), beide als Wiener Kalendertag — wie bei der Zuordnung im XLSX-Import.
func buildWindows(mps []domain.MeterPoint) map[string][]window {
	out := map[string][]window{}
	for _, mp := range mps {
		w := window{id: mp.ID, direction: mp.Energierichtung}
		if mp.RegistriertSeit != nil {
			s := viennaMidnight(*mp.RegistriertSeit, 0)
			w.start = &s
		}
		if mp.AbgemeldetAm != nil {
			e := viennaMidnight(*mp.AbgemeldetAm, 1)
			w.end = &e
		}
		out[mp.Zaehlpunkt] = append(out[mp.Zaehlpunkt], w)
	}
	return out
}

// resolve findet die Zeile, deren Fenster ts enthält; sonst den Ablehnungsgrund.
func resolve(ws []window, ts time.Time) (*window, string) {
	if len(ws) == 0 {
		return nil, "unknown_zaehlpunkt"
	}
	var earliest *time.Time
	for i := range ws {
		w := &ws[i]
		if w.start == nil {
			continue
		}
		if earliest == nil || w.start.Before(*earliest) {
			earliest = w.start
		}
		if !ts.Before(*w.start) && (w.end == nil || ts.Before(*w.end)) {
			return w, ""
		}
	}
	if earliest == nil || ts.Before(*earliest) {
		return nil, "before_registration"
	}
	return nil, "after_deregistration"
}

func finiteNonNeg(v *float64) bool {
	return v == nil || (!math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 && *v <= maxKwhPerInterval)
}

// toStored prüft die Werte gegen die Richtung und bildet sie auf die gespeicherten Spalten ab.
func toStored(in ReadingIn, direction string) (total, community, self float64, quality string, problem string) {
	quality = in.Qualitaet
	if quality == "" {
		quality = "L0"
	}
	if !oneOf(quality, readingQualities) {
		return 0, 0, 0, "", "qualitaet: erlaubt L0, L1, L2, L3"
	}
	for name, v := range map[string]*float64{"gesamt_kwh": in.GesamtKwh, "eigendeckung_kwh": in.EigendeckungKwh,
		"gemeinschaft_kwh": in.GemeinschaftKwh, "reststrom_kwh": in.ReststromKwh} {
		if !finiteNonNeg(v) {
			return 0, 0, 0, "", name + ": muss eine Zahl zwischen 0 und 100000 sein"
		}
	}
	switch direction {
	case "GENERATION":
		if in.GemeinschaftKwh == nil {
			return 0, 0, 0, "", "gemeinschaft_kwh: erforderlich für Einspeise-Zählpunkte (abrechnungsrelevant)"
		}
		if in.EigendeckungKwh != nil {
			return 0, 0, 0, "", "eigendeckung_kwh: nur für Bezugs-Zählpunkte"
		}
		community = *in.GemeinschaftKwh
		if in.ReststromKwh != nil {
			self = *in.ReststromKwh
		}
		total = community
	default: // CONSUMPTION
		if in.EigendeckungKwh == nil {
			return 0, 0, 0, "", "eigendeckung_kwh: erforderlich für Bezugs-Zählpunkte (abrechnungsrelevant)"
		}
		if in.ReststromKwh != nil {
			return 0, 0, 0, "", "reststrom_kwh: nur für Einspeise-Zählpunkte"
		}
		self = *in.EigendeckungKwh
		if in.GemeinschaftKwh != nil {
			community = *in.GemeinschaftKwh
		}
		total = self
	}
	// gesamt_kwh ist optional: liefert der Partner nur die gemeinschaftsbezogenen Werte, gilt der
	// abrechnungsrelevante Wert auch als Gesamtwert (Netzbezug/Resteinspeisung sind dann 0).
	if in.GesamtKwh != nil {
		total = *in.GesamtKwh
	}
	return total, community, self, quality, ""
}

func parseSlot(s string, now time.Time) (time.Time, string) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return t, "zeitpunkt: RFC 3339 mit Zeitzone/Offset erforderlich (z. B. 2026-05-01T00:15:00+02:00)"
	}
	if t.Second() != 0 || t.Nanosecond() != 0 || t.Minute()%15 != 0 {
		return t, "zeitpunkt: muss auf :00/:15/:30/:45 ausgerichtet sein"
	}
	if t.After(now.Add(24 * time.Hour)) {
		return t, "zeitpunkt: liegt in der Zukunft"
	}
	if t.Year() < 2000 {
		return t, "zeitpunkt: unplausibel"
	}
	return t.UTC(), ""
}

// processReadings validiert und ordnet die Messwerte zu (ohne zu schreiben).
func processReadings(req ReadingsRequest, windows map[string][]window, now time.Time) ([]domain.EnergyReading, readingsResult) {
	res := readingsResult{Received: len(req.Readings), Examples: []rejectExample{}}
	reject := func(in ReadingIn, counter *int, why string) {
		*counter++
		if len(res.Examples) < maxRejectExamples {
			res.Examples = append(res.Examples, rejectExample{Zaehlpunkt: in.Zaehlpunkt, Zeitpunkt: in.Zeitpunkt, Grund: why})
		}
	}
	type key struct {
		mp uuid.UUID
		ts int64
	}
	seen := map[key]bool{}
	var out []domain.EnergyReading
	var minTs, maxTs time.Time
	for _, in := range req.Readings {
		zp := strings.ToUpper(strings.TrimSpace(in.Zaehlpunkt))
		ts, why := parseSlot(in.Zeitpunkt, now)
		if why != "" {
			reject(in, &res.Rejected.InvalidTimestamp, why)
			continue
		}
		w, reason := resolve(windows[zp], ts)
		switch reason {
		case "unknown_zaehlpunkt":
			reject(in, &res.Rejected.UnknownZaehlpunkt, "Zählpunkt in dieser EEG unbekannt")
			continue
		case "before_registration":
			reject(in, &res.Rejected.BeforeRegistration, "Zeitpunkt liegt vor registriert_seit")
			continue
		case "after_deregistration":
			reject(in, &res.Rejected.AfterDeregistration, "Zeitpunkt liegt nach abgemeldet_am")
			continue
		}
		total, community, self, quality, problem := toStored(in, w.direction)
		if problem != "" {
			reject(in, &res.Rejected.InvalidValue, problem)
			continue
		}
		k := key{w.id, ts.Unix()}
		if seen[k] {
			reject(in, &res.Rejected.Duplicate, "Zählpunkt/Zeitpunkt im Request doppelt")
			continue
		}
		seen[k] = true
		if len(out) == 0 || ts.Before(minTs) {
			minTs = ts
		}
		if len(out) == 0 || ts.After(maxTs) {
			maxTs = ts
		}
		out = append(out, domain.EnergyReading{MeterPointID: w.id, Ts: ts, WhTotal: total, WhCommunity: community,
			WhSelf: self, Source: sourceAPI, Quality: quality})
	}
	if len(out) > 0 {
		res.Period = &struct {
			Von time.Time `json:"von"`
			Bis time.Time `json:"bis"`
		}{minTs.In(viennaLoc()), maxTs.In(viennaLoc()).Add(15 * time.Minute)}
	}
	return out, res
}

func (d *Deps) postReadings(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	var req ReadingsRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if len(req.Readings) == 0 || len(req.Readings) > maxReadingsPerRequest {
		WriteValidation(w, r, []FieldError{{Field: "readings", Message: fmt.Sprintf("1 bis %d Werte erforderlich", maxReadingsPerRequest)}})
		return
	}
	if req.Mode == "" {
		req.Mode = "overwrite"
	}
	if req.Mode != "overwrite" && req.Mode != "skip" {
		WriteValidation(w, r, []FieldError{{Field: "mode", Message: "erlaubt: overwrite, skip"}})
		return
	}
	mps, err := d.Master.MeterPoints.ListByEeg(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	stored, res := processReadings(req, buildWindows(mps), time.Now())
	res.DryRun = req.DryRun

	if res.Rejected.total() > 0 && !req.Partial {
		// Alles oder nichts: nichts wird geschrieben, die Gründe stehen im Problem.
		p := Problem{Status: http.StatusUnprocessableEntity, Code: CodeValidationFailed, Title: "Messwerte abgewiesen",
			Detail: fmt.Sprintf("%d von %d Werten sind ungültig; es wurde nichts übernommen (partial=true übernimmt die gültigen)",
				res.Rejected.total(), res.Received),
			Extra: map[string]any{"rejected": res.Rejected, "examples": res.Examples}}
		writeProblem(w, r, p)
		return
	}
	br, err := d.Master.Readings.UpsertReadingsBatch(r.Context(), stored, req.Mode == "skip", req.DryRun)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	res.Inserted, res.Updated, res.Unchanged, res.Skipped = br.Inserted, br.Updated, br.Unchanged, br.Skipped
	writeJSON(w, http.StatusOK, res)
}

// ---- Lesen ----

type readingOut struct {
	Zaehlpunkt      string   `json:"zaehlpunkt"`
	Zeitpunkt       string   `json:"zeitpunkt"`
	GesamtKwh       float64  `json:"gesamt_kwh"`
	EigendeckungKwh *float64 `json:"eigendeckung_kwh,omitempty"`
	GemeinschaftKwh float64  `json:"gemeinschaft_kwh"`
	ReststromKwh    *float64 `json:"reststrom_kwh,omitempty"`
	Qualitaet       string   `json:"qualitaet"`
}

func parseDay(w http.ResponseWriter, r *http.Request, field string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get(field), viennaLoc())
	if err != nil {
		WriteValidation(w, r, []FieldError{{Field: field, Message: "erforderlich, Format YYYY-MM-DD (Wiener Kalendertag)"}})
		return t, false
	}
	return t, true
}

func (d *Deps) getReadings(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	zp := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("zaehlpunkt")))
	if !zaehlpunktRe.MatchString(zp) {
		WriteValidation(w, r, []FieldError{{Field: "zaehlpunkt", Message: "erforderlich (AT + 31 Ziffern)"}})
		return
	}
	von, ok1 := parseDay(w, r, "von")
	if !ok1 {
		return
	}
	bis, ok2 := parseDay(w, r, "bis")
	if !ok2 {
		return
	}
	if bis.Before(von) || bis.Sub(von) > 93*24*time.Hour {
		WriteValidation(w, r, []FieldError{{Field: "bis", Message: "nicht vor von, Zeitraum höchstens 93 Tage"}})
		return
	}
	limit := 1000
	if s := r.URL.Query().Get("limit"); s != "" {
		var n int
		if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n < 1 || n > 5000 {
			WriteValidation(w, r, []FieldError{{Field: "limit", Message: "1 bis 5000"}})
			return
		}
		limit = n
	}
	var after *time.Time
	if s := r.URL.Query().Get("cursor"); s != "" {
		c, err := DecodeCursor(s)
		if err != nil {
			WriteValidation(w, r, []FieldError{{Field: "cursor", Message: "ungültiger Cursor"}})
			return
		}
		after = &c.T
	}
	rows, err := d.Master.Readings.ListReadingsForZaehlpunkt(r.Context(), eeg.ID, zp, von, viennaMidnight(bis, 1), after, limit)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		c := EncodeCursor(Cursor{T: rows[len(rows)-1].Ts, ID: uuid.Nil})
		next = &c
	}
	items := make([]readingOut, 0, len(rows))
	for _, s := range rows {
		o := readingOut{Zaehlpunkt: zp, Zeitpunkt: s.Ts.In(viennaLoc()).Format(time.RFC3339), GesamtKwh: s.Total, GemeinschaftKwh: s.Community, Qualitaet: s.Quality}
		self := s.Self
		if s.Energierichtung == "GENERATION" {
			o.ReststromKwh = &self
		} else {
			o.EigendeckungKwh = &self
		}
		items = append(items, o)
	}
	writeJSON(w, http.StatusOK, Page[readingOut]{Items: items, NextCursor: next})
}

func (d *Deps) getCoverage(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	von, ok1 := parseDay(w, r, "von")
	if !ok1 {
		return
	}
	bis, ok2 := parseDay(w, r, "bis")
	if !ok2 {
		return
	}
	if bis.Before(von) || bis.Sub(von) > 400*24*time.Hour {
		WriteValidation(w, r, []FieldError{{Field: "bis", Message: "nicht vor von, Zeitraum höchstens 400 Tage"}})
		return
	}
	gaps, err := d.Master.Readings.MissingIntervalDetails(r.Context(), eeg.ID, von, viennaMidnight(bis, 1).Add(-time.Second))
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i].Zaehlpunkt < gaps[j].Zaehlpunkt })
	if gaps == nil {
		gaps = []repository.MeterPointGapDetail{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"von": von.Format("2006-01-02"), "bis": bis.Format("2006-01-02"),
		"complete": len(gaps) == 0, "gaps": gaps,
	})
}
