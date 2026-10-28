package handler

// ECType/ShareType der Gemeinschaft gegenüber dem Netzbetreiber. Standard: aus dem
// Gemeinschaftstyp abgeleitet (domain.ShareTypeFor); eine EEG kann zwischen RC_R
// (regional) und RC_L (lokal) wählen.

import (
	"encoding/json"
	"net/http"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// GetEdaShareType handles GET /api/v1/eegs/{eegID}/eda-share-type →
// {"share_type": "<stored, may be empty>", "effective": "RC_R", "selectable": ["RC_R","RC_L"]}
func (h *EEGHandler) GetEdaShareType(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	stored, err := h.eegRepo.EdaShareType(r.Context(), eeg.ID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	writeEdaShareType(w, eeg.GemeinschaftTyp, stored)
}

// PutEdaShareType handles PUT /api/v1/eegs/{eegID}/eda-share-type — same access as
// the EEG settings form that sends it. Body {"share_type": "" | "RC_R" | "RC_L"};
// RC_R/RC_L only for an EEG.
func (h *EEGHandler) PutEdaShareType(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body struct {
		ShareType *string `json:"share_type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ShareType == nil {
		jsonError(w, `invalid request body, expected {"share_type": ""|"RC_R"|"RC_L"}`, http.StatusBadRequest)
		return
	}
	if !domain.ValidShareTypeOverride(eeg.GemeinschaftTyp, *body.ShareType) {
		jsonError(w, "share_type not allowed for this Gemeinschaftstyp", http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.SetEdaShareType(r.Context(), eeg.ID, *body.ShareType); err != nil {
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	writeEdaShareType(w, eeg.GemeinschaftTyp, *body.ShareType)
}

func writeEdaShareType(w http.ResponseWriter, typ, stored string) {
	selectable := []string{}
	if typ == domain.GemeinschaftEEG {
		selectable = []string{"RC_R", "RC_L"}
	}
	jsonOK(w, map[string]any{
		"share_type": stored,
		"effective":  domain.ShareTypeFor(typ, stored),
		"selectable": selectable,
	})
}
