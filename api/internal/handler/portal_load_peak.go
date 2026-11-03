package handler

// „Lastspitze" im Mitgliederportal.
//
// Ab 2027 enthält das Netzentgelt einen Leistungspreis. Bemessen wird er an der
// höchsten mittleren Viertelstunden-Leistung jedes Kalendermonats (Netzbezug am
// Zähler), mit einem günstigeren Preis bis 10 kW, einem höheren für den Teil darüber
// und einer Mindestleistung von 2 kW. Strom aus der Energiegemeinschaft senkt diesen
// Wert nach dem derzeitigen Entwurf nicht — maßgeblich ist der gesamte Bezug am
// Zählpunkt, bei uns wh_total (G.01) der Verbrauchs-Zählpunkte.
//
// Die beiden Endpunkte zeigen das schon heute: die Monatsspitzen der letzten zwölf
// Monate je Verbrauchs-Zählpunkt und, für einen Monat, jede Viertelstunde als kW.
// Preise rechnet das Portal bewusst nicht aus, solange die Tarifverordnung fehlt.
//
// Ob eine EEG den Tab zeigt, steuert eegs.load_peak_portal_enabled (Standard aus);
// ausgeschaltet antworten die Portal-Endpunkte mit 404.

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	// Grenze zwischen dem günstigeren und dem teureren Leistungspreis (kW).
	loadPeakThresholdKw = 10.0
	// Mindestens verrechnete Leistung (kW).
	loadPeakMinKw = 2.0
	// Anzahl der Monate in der Übersicht, der laufende eingeschlossen.
	loadPeakMonthCount = 12
	// Ab diesem Anteil gelieferter Viertelstunden gilt ein vergangener Monat als
	// vollständig.
	loadPeakCompleteShare = 0.9
)

type loadPeakMonth struct {
	Month string `json:"month"` // YYYY-MM
	// PeakKw fehlt, wenn es in diesem Monat keine Messwerte gibt.
	PeakKw *float64 `json:"peak_kw"`
	// PeakAt ist der Beginn der höchsten Viertelstunde (RFC 3339, UTC).
	PeakAt        *time.Time `json:"peak_at,omitempty"`
	QhOver        int        `json:"qh_over_threshold"`
	DaysOver      int        `json:"days_over_threshold"`
	Slots         int        `json:"slots"`
	ExpectedSlots int        `json:"expected_slots"`
	// Complete: vergangener Monat mit mindestens 90 % der Viertelstunden.
	Complete bool `json:"complete"`
	// Current: der laufende Monat, Werte also „bisher".
	Current bool `json:"current"`
}

type loadPeakMeterPoint struct {
	MeterPointID string          `json:"meter_point_id"`
	Zaehlpunkt   string          `json:"zaehlpunkt"`
	Months       []loadPeakMonth `json:"months"`
}

type loadPeaksResponse struct {
	ThresholdKw float64              `json:"threshold_kw"`
	MinKw       float64              `json:"min_kw"`
	MeterPoints []loadPeakMeterPoint `json:"meter_points"`
}

type loadPeakDay struct {
	Date string `json:"date"` // YYYY-MM-DD
	// Kw: 96 Werte je Wiener Uhrzeit (Index = Stunde×4 + Minute/15), null = kein
	// Messwert. Am Tag der Zeitumstellung im Herbst teilen sich die beiden
	// Viertelstunden zwischen 2 und 3 Uhr einen Platz — es zählt der höhere Wert.
	Kw []*float64 `json:"kw"`
}

type loadPeakSlot struct {
	At time.Time `json:"at"`
	Kw float64   `json:"kw"`
}

type loadPeakDetailResponse struct {
	MeterPointID string         `json:"meter_point_id"`
	Zaehlpunkt   string         `json:"zaehlpunkt"`
	Month        string         `json:"month"`
	ThresholdKw  float64        `json:"threshold_kw"`
	MinKw        float64        `json:"min_kw"`
	Days         []loadPeakDay  `json:"days"`
	Top          []loadPeakSlot `json:"top"`
}

func loadPeakVienna() *time.Location {
	if loc, err := time.LoadLocation("Europe/Vienna"); err == nil {
		return loc
	}
	return time.UTC
}

// loadPeakMonthStarts liefert die Monatsanfänge (Wien, 00:00) der letzten n Monate
// bis einschließlich des laufenden, aufsteigend.
func loadPeakMonthStarts(now time.Time, loc *time.Location, n int) []time.Time {
	l := now.In(loc)
	cur := time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
	out := make([]time.Time, n)
	for i := 0; i < n; i++ {
		out[i] = cur.AddDate(0, i-(n-1), 0)
	}
	return out
}

// loadPeakExpectedSlots zählt die Viertelstunden eines Wiener Kalendermonats — mit
// Zeitumstellung 4 mehr bzw. weniger als Tage × 96.
func loadPeakExpectedSlots(monthStart time.Time) int {
	return int(monthStart.AddDate(0, 1, 0).Sub(monthStart) / (15 * time.Minute))
}

func loadPeakRound2(v float64) float64 { return math.Round(v*100) / 100 }

// buildLoadPeakMonths ordnet die Abfragezeilen den Monaten zu. Monate ohne Daten
// bleiben mit PeakKw=nil in der Liste, damit das Diagramm lückenlos zwölf Säulen hat.
func buildLoadPeakMonths(starts []time.Time, rows []repository.LoadPeakMonthRow, now time.Time) []loadPeakMonth {
	byMonth := make(map[string]repository.LoadPeakMonthRow, len(rows))
	for _, r := range rows {
		byMonth[r.Month] = r
	}
	out := make([]loadPeakMonth, 0, len(starts))
	for i, s := range starts {
		key := s.Format("2006-01")
		m := loadPeakMonth{
			Month:         key,
			ExpectedSlots: loadPeakExpectedSlots(s),
			Current:       i == len(starts)-1 && now.Before(s.AddDate(0, 1, 0)),
		}
		if r, ok := byMonth[key]; ok && r.Slots > 0 {
			peak := loadPeakRound2(r.PeakKw)
			at := r.PeakAt.UTC()
			m.PeakKw = &peak
			m.PeakAt = &at
			m.QhOver = r.QhOver
			m.DaysOver = r.DaysOver
			m.Slots = r.Slots
			m.Complete = !m.Current && float64(r.Slots) >= loadPeakCompleteShare*float64(m.ExpectedSlots)
		}
		out = append(out, m)
	}
	return out
}

// buildLoadPeakDays legt die Viertelstundenwerte eines Monats als Tage × 96 ab.
func buildLoadPeakDays(monthStart time.Time, readings []repository.LoadPeakReading, loc *time.Location) []loadPeakDay {
	next := monthStart.AddDate(0, 1, 0)
	var days []loadPeakDay
	index := map[string]int{}
	for d := monthStart; d.Before(next); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		index[key] = len(days)
		days = append(days, loadPeakDay{Date: key, Kw: make([]*float64, 96)})
	}
	for _, r := range readings {
		l := r.Ts.In(loc)
		i, ok := index[l.Format("2006-01-02")]
		if !ok {
			continue
		}
		slot := l.Hour()*4 + l.Minute()/15
		v := loadPeakRound2(r.Kw)
		if cur := days[i].Kw[slot]; cur == nil || v > *cur {
			days[i].Kw[slot] = &v
		}
	}
	return days
}

// topLoadPeaks liefert die n höchsten Viertelstunden, bei Gleichstand die frühere zuerst.
func topLoadPeaks(readings []repository.LoadPeakReading, n int) []loadPeakSlot {
	s := make([]repository.LoadPeakReading, len(readings))
	copy(s, readings)
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].Kw != s[j].Kw {
			return s[i].Kw > s[j].Kw
		}
		return s[i].Ts.Before(s[j].Ts)
	})
	if len(s) > n {
		s = s[:n]
	}
	out := make([]loadPeakSlot, len(s))
	for i, r := range s {
		out[i] = loadPeakSlot{At: r.Ts.UTC(), Kw: loadPeakRound2(r.Kw)}
	}
	return out
}

func writeLoadPeak(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// loadPeakError ist ein Fehler mit HTTP-Status, gemeinsam für Portal und App.
type loadPeakError struct {
	status int
	msg    string
}

func (e *loadPeakError) Error() string { return e.msg }

func writeLoadPeakError(w http.ResponseWriter, err error) {
	if e, ok := err.(*loadPeakError); ok {
		jsonError(w, e.msg, e.status)
		return
	}
	jsonError(w, "query error", http.StatusInternalServerError)
}

// computeLoadPeaksFor liefert die Monatsübersicht eines Mitglieds. Unabhängig vom
// Portal-Handler, damit sie auch andere Aufrufer nutzen können.
func computeLoadPeaksFor(ctx context.Context, repo *repository.ReadingRepository, memberID, eegID uuid.UUID) (loadPeaksResponse, error) {
	loc := loadPeakVienna()
	now := time.Now()
	starts := loadPeakMonthStarts(now, loc, loadPeakMonthCount)
	from, to := starts[0], starts[len(starts)-1].AddDate(0, 1, 0)

	mps, err := repo.LoadPeakMeterPoints(ctx, eegID, memberID, from)
	if err != nil {
		return loadPeaksResponse{}, err
	}
	rows, err := repo.LoadPeakMonths(ctx, eegID, memberID, from, to, loadPeakThresholdKw)
	if err != nil {
		return loadPeaksResponse{}, err
	}
	byMP := map[uuid.UUID][]repository.LoadPeakMonthRow{}
	for _, row := range rows {
		byMP[row.MeterPointID] = append(byMP[row.MeterPointID], row)
	}
	resp := loadPeaksResponse{
		ThresholdKw: loadPeakThresholdKw,
		MinKw:       loadPeakMinKw,
		MeterPoints: make([]loadPeakMeterPoint, 0, len(mps)),
	}
	for _, mp := range mps {
		resp.MeterPoints = append(resp.MeterPoints, loadPeakMeterPoint{
			MeterPointID: mp.ID.String(),
			Zaehlpunkt:   mp.Zaehlpunkt,
			Months:       buildLoadPeakMonths(starts, byMP[mp.ID], now),
		})
	}
	return resp, nil
}

// computeLoadPeakDetailFor liefert die Viertelstunden eines Monats. meterPointID und
// month kommen ungeprüft aus der Anfrage; Fehler tragen ihren HTTP-Status.
func computeLoadPeakDetailFor(ctx context.Context, repo *repository.ReadingRepository, memberID, eegID uuid.UUID, meterPointID, month string) (loadPeakDetailResponse, error) {
	mpID, err := uuid.Parse(strings.TrimSpace(meterPointID))
	if err != nil {
		return loadPeakDetailResponse{}, &loadPeakError{http.StatusBadRequest, "invalid meter_point_id"}
	}
	loc := loadPeakVienna()
	m, err := time.ParseInLocation("2006-01", strings.TrimSpace(month), loc)
	if err != nil {
		return loadPeakDetailResponse{}, &loadPeakError{http.StatusBadRequest, "invalid month"}
	}
	starts := loadPeakMonthStarts(time.Now(), loc, loadPeakMonthCount)
	if m.Before(starts[0]) || m.After(starts[len(starts)-1]) {
		return loadPeakDetailResponse{}, &loadPeakError{http.StatusBadRequest, "month out of range"}
	}
	zp, readings, found, err := repo.LoadPeakReadings(ctx, eegID, memberID, mpID, m, m.AddDate(0, 1, 0))
	if err != nil {
		return loadPeakDetailResponse{}, err
	}
	if !found {
		return loadPeakDetailResponse{}, &loadPeakError{http.StatusNotFound, "not found"}
	}
	return loadPeakDetailResponse{
		MeterPointID: mpID.String(),
		Zaehlpunkt:   zp,
		Month:        m.Format("2006-01"),
		ThresholdKw:  loadPeakThresholdKw,
		MinKw:        loadPeakMinKw,
		Days:         buildLoadPeakDays(m, readings, loc),
		Top:          topLoadPeaks(readings, 5),
	}, nil
}

func (h *MemberPortalHandler) computeLoadPeaks(ctx context.Context, memberID, eegID uuid.UUID) (loadPeaksResponse, error) {
	return computeLoadPeaksFor(ctx, h.readingRepo, memberID, eegID)
}

func (h *MemberPortalHandler) computeLoadPeakDetail(ctx context.Context, memberID, eegID uuid.UUID, meterPointID, month string) (loadPeakDetailResponse, error) {
	return computeLoadPeakDetailFor(ctx, h.readingRepo, memberID, eegID, meterPointID, month)
}

// GetLoadPeaks handles GET /api/v1/public/portal/load-peaks
//
//	@Summary		Lastspitze: Monatsspitzen der letzten 12 Monate
//	@Description	Je Verbrauchs-Zählpunkt des Mitglieds die höchste Viertelstunden-Leistung (kW) jedes Wiener Kalendermonats, die Anzahl der Viertelstunden und Tage über 10 kW sowie die Datenabdeckung. Der laufende Monat ist enthalten (current=true). 404, wenn die EEG den Tab nicht zeigt.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Success		200					{object}	loadPeaksResponse
//	@Failure		401					{object}	map[string]string
//	@Failure		500					{object}	map[string]string
//	@Router			/public/portal/load-peaks [get]
func (h *MemberPortalHandler) GetLoadPeaks(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.loadPeakPortalEnabled(w, r, eegID) {
		return
	}
	resp, err := h.computeLoadPeaks(r.Context(), memberID, eegID)
	if err != nil {
		writeLoadPeakError(w, err)
		return
	}
	writeLoadPeak(w, resp)
}

// GetLoadPeakDetail handles GET /api/v1/public/portal/load-peaks/detail?meter_point_id=&month=YYYY-MM
//
//	@Summary		Lastspitze: jede Viertelstunde eines Monats
//	@Description	Viertelstunden-Leistung (kW) eines Verbrauchs-Zählpunkts des Mitglieds für einen Wiener Kalendermonat als Tage × 96, dazu die fünf höchsten Viertelstunden. Nur Monate aus der Übersicht (letzte 12). 404, wenn die EEG den Tab nicht zeigt.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Param			meter_point_id		query		string	true	"Verbrauchs-Zählpunkt (UUID)"
//	@Param			month				query		string	true	"Monat YYYY-MM"
//	@Success		200					{object}	loadPeakDetailResponse
//	@Failure		400					{object}	map[string]string
//	@Failure		401					{object}	map[string]string
//	@Failure		404					{object}	map[string]string
//	@Failure		500					{object}	map[string]string
//	@Router			/public/portal/load-peaks/detail [get]
func (h *MemberPortalHandler) GetLoadPeakDetail(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.loadPeakPortalEnabled(w, r, eegID) {
		return
	}
	resp, err := h.computeLoadPeakDetail(r.Context(), memberID, eegID,
		r.URL.Query().Get("meter_point_id"), r.URL.Query().Get("month"))
	if err != nil {
		writeLoadPeakError(w, err)
		return
	}
	writeLoadPeak(w, resp)
}

// GetLoadPeakSettings handles GET /api/v1/public/portal/load-peaks/settings →
// {"enabled": bool, "info_url": string}. Cheap check for the dashboard whether to show
// the tab; info_url is the optional explanation link (eegs.load_peak_info_url).
func (h *MemberPortalHandler) GetLoadPeakSettings(w http.ResponseWriter, r *http.Request) {
	_, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	enabled, err := h.eegRepo.LoadPeakPortalEnabled(r.Context(), eegID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	infoURL := ""
	if enabled {
		infoURL, _ = h.eegRepo.LoadPeakInfoURL(r.Context(), eegID)
	}
	writeLoadPeak(w, map[string]any{"enabled": enabled, "info_url": infoURL})
}

// loadPeakPortalEnabled writes 404 (or 500) and returns false when the EEG doesn't
// show the "Lastspitze" tab.
func (h *MemberPortalHandler) loadPeakPortalEnabled(w http.ResponseWriter, r *http.Request, eegID uuid.UUID) bool {
	enabled, err := h.eegRepo.LoadPeakPortalEnabled(r.Context(), eegID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return false
	}
	if !enabled {
		jsonError(w, "not enabled for this community", http.StatusNotFound)
		return false
	}
	return true
}
