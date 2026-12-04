package handler

// Übertragungsweg der EDA-Nachrichten je EEG: MAIL (edanet-Gateway) oder PONTON
// (PONTON X/P Messenger). Der Worker entscheidet beim Senden je EEG danach.

import (
	"encoding/json"
	"net/http"

	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// GetEdaTransport handles GET /api/v1/eegs/{eegID}/eda-transport →
// {"transport": "MAIL", "selectable": ["MAIL","PONTON"]}
func (h *EEGHandler) GetEdaTransport(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	v, err := h.eegRepo.EdaTransport(r.Context(), eeg.ID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	writeEdaTransport(w, v)
}

// PutEdaTransport handles PUT /api/v1/eegs/{eegID}/eda-transport — same access as
// the EEG settings form that sends it. Body {"transport": "MAIL" | "PONTON"}.
// PONTON needs the EEG's Marktpartner-ID: it is the sender the Messenger routes by.
func (h *EEGHandler) PutEdaTransport(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body struct {
		Transport *string `json:"transport"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Transport == nil {
		jsonError(w, `invalid request body, expected {"transport": "MAIL"|"PONTON"}`, http.StatusBadRequest)
		return
	}
	v := *body.Transport
	if v != repository.EdaTransportMail && v != repository.EdaTransportPonton {
		jsonError(w, `transport must be "MAIL" or "PONTON"`, http.StatusBadRequest)
		return
	}
	if v == repository.EdaTransportPonton && eeg.EdaMarktpartnerID == "" {
		jsonError(w, "Marktpartner-ID der EEG fehlt (EDA-Tab) — sie ist der Absender gegenüber Ponton", http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.SetEdaTransport(r.Context(), eeg.ID, v); err != nil {
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	writeEdaTransport(w, v)
}

func writeEdaTransport(w http.ResponseWriter, v string) {
	jsonOK(w, map[string]any{
		"transport":  v,
		"selectable": []string{repository.EdaTransportMail, repository.EdaTransportPonton},
	})
}
