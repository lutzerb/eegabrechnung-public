package handler

// Schalter je EEG für den Portal-Tab „Lastspitze“ (eegs.load_peak_portal_enabled).
// Eigene Abfragen in repository/load_peak.go, nicht Teil des EEG-Scans.

import (
	"encoding/json"
	"net/http"
)

// GetLoadPeakSettings handles GET /api/v1/eegs/{eegID}/load-peaks/settings → {"enabled": bool}.
func (h *EEGHandler) GetLoadPeakSettings(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	enabled, err := h.eegRepo.LoadPeakPortalEnabled(r.Context(), eeg.ID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"enabled": enabled})
}

// PutLoadPeakSettings handles PUT /api/v1/eegs/{eegID}/load-peaks/settings — same access
// as the EEG settings form that sends it. Body {"enabled": true|false}.
func (h *EEGHandler) PutLoadPeakSettings(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Enabled == nil {
		jsonError(w, `invalid request body, expected {"enabled": true|false}`, http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.SetLoadPeakPortalEnabled(r.Context(), eeg.ID, *body.Enabled); err != nil {
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"enabled": *body.Enabled})
}
