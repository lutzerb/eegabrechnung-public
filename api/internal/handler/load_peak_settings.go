package handler

// Schalter je EEG für den Portal-Tab „Lastspitze“ (eegs.load_peak_portal_enabled) und
// optionaler Erklär-Link im Tab (eegs.load_peak_info_url). Eigene Abfragen in
// repository/load_peak.go, nicht Teil des EEG-Scans.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

const maxLoadPeakInfoURLLen = 500

// normalizeLoadPeakInfoURL trims the value and reports whether it may be stored:
// empty (= no link) or an absolute https URL with a host, at most 500 characters.
func normalizeLoadPeakInfoURL(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	if len(s) > maxLoadPeakInfoURLLen || !strings.HasPrefix(strings.ToLower(s), "https://") {
		return "", false
	}
	if strings.ContainsAny(s, " \t\r\n\"<>") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", false
	}
	return s, true
}

// GetLoadPeakSettings handles GET /api/v1/eegs/{eegID}/load-peaks/settings →
// {"enabled": bool, "info_url": string}.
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
	infoURL, err := h.eegRepo.LoadPeakInfoURL(r.Context(), eeg.ID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"enabled": enabled, "info_url": infoURL})
}

// PutLoadPeakSettings handles PUT /api/v1/eegs/{eegID}/load-peaks/settings — same access
// as the EEG settings form that sends it. Body {"enabled": true|false, "info_url": "…"};
// without info_url the stored link stays.
func (h *EEGHandler) PutLoadPeakSettings(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body struct {
		Enabled *bool   `json:"enabled"`
		InfoURL *string `json:"info_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Enabled == nil {
		jsonError(w, `invalid request body, expected {"enabled": true|false}`, http.StatusBadRequest)
		return
	}
	if body.InfoURL != nil {
		v, ok := normalizeLoadPeakInfoURL(*body.InfoURL)
		if !ok {
			jsonError(w, "info_url must be empty or an https:// URL (max. 500 characters)", http.StatusBadRequest)
			return
		}
		body.InfoURL = &v
	}
	if err := h.eegRepo.SetLoadPeakPortalEnabled(r.Context(), eeg.ID, *body.Enabled); err != nil {
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	if body.InfoURL != nil {
		if err := h.eegRepo.SetLoadPeakInfoURL(r.Context(), eeg.ID, *body.InfoURL); err != nil {
			jsonError(w, "failed to save settings", http.StatusInternalServerError)
			return
		}
	}
	infoURL, _ := h.eegRepo.LoadPeakInfoURL(r.Context(), eeg.ID)
	jsonOK(w, map[string]any{"enabled": *body.Enabled, "info_url": infoURL})
}
