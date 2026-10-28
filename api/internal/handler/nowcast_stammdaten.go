package handler

// Now-Cast-Stammdaten (Datenvertrag mit einem Now-Cast-Dienst, Teil 1): der
// Wetterstandort der EEG und die Anlagendaten je Zählpunkt (kWp, Speicher).
// Nur für die Verwaltung der EEG; nach außen gibt dieser Teil nichts heraus.

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// maxKapazitaetTage begrenzt GET .../nowcast/kapazitaet.
const maxKapazitaetTage = 400

// GetNowcastStammdaten handles GET /api/v1/eegs/{eegID}/nowcast/stammdaten →
// {"wetter_lat": 47.96, "wetter_lon": 16.21, "heute": {KapazitaetTag}}
func (h *EEGHandler) GetNowcastStammdaten(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	h.writeNowcastStammdaten(w, r, eeg.ID)
}

// PutNowcastStandort handles PUT /api/v1/eegs/{eegID}/nowcast/standort —
// body {"wetter_lat": 47.957, "wetter_lon": 16.214} oder beide null. Gespeichert
// wird auf zwei Nachkommastellen gerundet (Gemeindeebene).
func (h *EEGHandler) PutNowcastStandort(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body domain.Standort
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, `invalid request body, expected {"wetter_lat": number|null, "wetter_lon": number|null}`, http.StatusBadRequest)
		return
	}
	s, err := body.Normalize()
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.SetNowcastStandort(r.Context(), eeg.ID, s); err != nil {
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	h.writeNowcastStammdaten(w, r, eeg.ID)
}

// GetNowcastKapazitaet handles GET /api/v1/eegs/{eegID}/nowcast/kapazitaet?von=YYYY-MM-DD&bis=YYYY-MM-DD
// → [{KapazitaetTag}, …], höchstens 400 Tage.
func (h *EEGHandler) GetNowcastKapazitaet(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	von, err1 := time.Parse("2006-01-02", r.URL.Query().Get("von"))
	bis, err2 := time.Parse("2006-01-02", r.URL.Query().Get("bis"))
	if err1 != nil || err2 != nil || bis.Before(von) || bis.Sub(von) > maxKapazitaetTage*24*time.Hour {
		jsonError(w, "von/bis als YYYY-MM-DD, bis >= von, höchstens 400 Tage", http.StatusBadRequest)
		return
	}
	perioden, err := h.eegRepo.NowcastAnlagenPerioden(r.Context(), eeg.ID, von, bis)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, domain.KapazitaetJeTag(perioden, von, bis))
}

// GetMeterPointAnlage handles GET /api/v1/eegs/{eegID}/meter-points/{meterPointID}/anlage
// → {"pv_kwp": 9.8, "speicher_kwh": null}
func (h *EEGHandler) GetMeterPointAnlage(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	mpID, err := uuid.Parse(chi.URLParam(r, "meterPointID"))
	if err != nil {
		jsonError(w, "invalid meter point ID", http.StatusBadRequest)
		return
	}
	a, err := h.eegRepo.MeterPointAnlage(r.Context(), eeg.ID, mpID)
	if err != nil {
		jsonError(w, "meter point not found", http.StatusNotFound)
		return
	}
	jsonOK(w, a)
}

// PutMeterPointAnlage handles PUT /api/v1/eegs/{eegID}/meter-points/{meterPointID}/anlage —
// body {"pv_kwp": number|null, "speicher_kwh": number|null}; null = unbekannt.
func (h *EEGHandler) PutMeterPointAnlage(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	mpID, err := uuid.Parse(chi.URLParam(r, "meterPointID"))
	if err != nil {
		jsonError(w, "invalid meter point ID", http.StatusBadRequest)
		return
	}
	var a domain.Anlage
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		jsonError(w, `invalid request body, expected {"pv_kwp": number|null, "speicher_kwh": number|null}`, http.StatusBadRequest)
		return
	}
	if err := a.Validate(); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.SetMeterPointAnlage(r.Context(), eeg.ID, mpID, a); err != nil {
		if errors.Is(err, repository.ErrMeterPointNotInEEG) {
			jsonError(w, "meter point not found", http.StatusNotFound)
			return
		}
		jsonError(w, "failed to save", http.StatusInternalServerError)
		return
	}
	jsonOK(w, a)
}

func (h *EEGHandler) writeNowcastStammdaten(w http.ResponseWriter, r *http.Request, eegID uuid.UUID) {
	s, err := h.eegRepo.NowcastStandort(r.Context(), eegID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	heute := viennaToday()
	perioden, err := h.eegRepo.NowcastAnlagenPerioden(r.Context(), eegID, heute, heute)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{
		"wetter_lat": s.Lat,
		"wetter_lon": s.Lon,
		"heute":      domain.KapazitaetJeTag(perioden, heute, heute)[0],
	})
}

// viennaToday ist der heutige Wiener Kalendertag als UTC-Mitternacht.
func viennaToday() time.Time {
	now := time.Now()
	if loc, err := time.LoadLocation("Europe/Vienna"); err == nil {
		now = now.In(loc)
	}
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}
