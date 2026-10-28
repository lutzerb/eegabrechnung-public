package handler

// Grußformel der Mitgliederportal-Mails (Login-Link, IBAN-Änderung, E-Mail-Änderung) je
// EEG. Leer = „Ihr EEG-Team" wie bisher.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
)

// DefaultMailSignature is the closing line when an EEG hasn't set its own.
const DefaultMailSignature = "Ihr EEG-Team"

// maxMailSignatureLen bounds the closing line; it is a single line in a plain-text mail.
const maxMailSignatureLen = 200

// mailSignatureOrDefault returns the stored closing line or the default.
func mailSignatureOrDefault(sig string) string {
	if s := strings.TrimSpace(sig); s != "" {
		return s
	}
	return DefaultMailSignature
}

// mailSignature reads the EEG's closing line; on error the default is used so a
// mail is never held back by it.
func (h *MemberPortalHandler) mailSignature(eegID uuid.UUID) string {
	sig, err := h.eegRepo.MailSignature(context.Background(), eegID)
	if err != nil {
		slog.Warn("mail signature: falling back to default", "eeg_id", eegID, "error", err)
		return DefaultMailSignature
	}
	return mailSignatureOrDefault(sig)
}

// GetMailSettings handles GET /api/v1/eegs/{eegID}/mail-settings →
// {"signature": "<stored, may be empty>", "default_signature": "Ihr EEG-Team"}
func (h *EEGHandler) GetMailSettings(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	sig, err := h.eegRepo.MailSignature(r.Context(), eeg.ID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"signature": sig, "default_signature": DefaultMailSignature})
}

// PutMailSettings handles PUT /api/v1/eegs/{eegID}/mail-settings — same access as the
// EEG settings form that sends it. Body {"signature": "..."}; empty = default.
func (h *EEGHandler) PutMailSettings(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body struct {
		Signature *string `json:"signature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Signature == nil {
		jsonError(w, `invalid request body, expected {"signature": "..."}`, http.StatusBadRequest)
		return
	}
	// One line only: no header injection via line breaks, no runaway length.
	sig := strings.TrimSpace(mailutil.SanitizeHeaderValue(*body.Signature))
	if len([]rune(sig)) > maxMailSignatureLen {
		jsonError(w, "signature too long", http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.SetMailSignature(r.Context(), eeg.ID, sig); err != nil {
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"signature": sig, "default_signature": DefaultMailSignature})
}
