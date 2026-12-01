package handler

// Authentifizierung des Rechnungs-SMTP: Passwort (Standard) oder Microsoft-365-OAuth
// (XOAUTH2, Client-Credentials gegen die eigene App-Registrierung der EEG).

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/invoice"
)

// Tenant: GUID oder Domain (contoso.onmicrosoft.com); Client-ID: GUID.
var (
	oauthTenantRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]{0,127}$`)
	oauthClientRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// maxOAuthSecretLen bounds the client secret (Entra secrets are ~40 characters).
const maxOAuthSecretLen = 256

// GetSMTPAuth handles GET /api/v1/eegs/{eegID}/smtp-auth. The secret itself is never returned.
func (h *EEGHandler) GetSMTPAuth(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	mode := eeg.SMTPAuthMode
	if mode == "" {
		mode = invoice.SMTPAuthPassword
	}
	var expires *string
	if eeg.SMTPOAuthSecretExpiresAt != nil {
		s := eeg.SMTPOAuthSecretExpiresAt.Format("2006-01-02")
		expires = &s
	}
	jsonOK(w, map[string]any{
		"auth_mode":                mode,
		"tenant_id":                eeg.SMTPOAuthTenantID,
		"client_id":                eeg.SMTPOAuthClientID,
		"has_client_secret":        eeg.HasSMTPOAuthClientSecret,
		"client_secret_expires_at": expires,
		"mailbox":                  eeg.SMTPUser,
	})
}

// PutSMTPAuth handles PUT /api/v1/eegs/{eegID}/smtp-auth.
//
//	{"auth_mode":"password"|"microsoft_oauth","tenant_id":"…","client_id":"…",
//	 "client_secret":"…" (omitted/empty = keep stored),"client_secret_expires_at":"YYYY-MM-DD" ("" = clear, omitted = keep)}
func (h *EEGHandler) PutSMTPAuth(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var body struct {
		AuthMode      string  `json:"auth_mode"`
		TenantID      string  `json:"tenant_id"`
		ClientID      string  `json:"client_id"`
		ClientSecret  string  `json:"client_secret"`
		SecretExpires *string `json:"client_secret_expires_at"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	body.TenantID = strings.TrimSpace(body.TenantID)
	body.ClientID = strings.TrimSpace(body.ClientID)
	body.ClientSecret = strings.TrimSpace(body.ClientSecret)

	switch body.AuthMode {
	case invoice.SMTPAuthPassword:
		// Switching back keeps the app data stored so it can be re-enabled; only the mode changes.
		if err := h.eegRepo.SetSMTPOAuth(r.Context(), eeg.ID, invoice.SMTPAuthPassword, eeg.SMTPOAuthTenantID, eeg.SMTPOAuthClientID, nil, eeg.SMTPOAuthSecretExpiresAt); err != nil {
			slog.Error("set smtp auth mode", "eeg_id", eeg.ID, "error", err)
			jsonError(w, "failed to save settings", http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]any{"auth_mode": invoice.SMTPAuthPassword})
		return
	case invoice.SMTPAuthMicrosoftOAuth:
	default:
		jsonError(w, "auth_mode must be 'password' or 'microsoft_oauth'", http.StatusBadRequest)
		return
	}

	if !oauthTenantRe.MatchString(body.TenantID) {
		jsonError(w, "tenant_id must be a tenant GUID or domain", http.StatusBadRequest)
		return
	}
	if !oauthClientRe.MatchString(body.ClientID) {
		jsonError(w, "client_id must be a GUID", http.StatusBadRequest)
		return
	}
	if len(body.ClientSecret) > maxOAuthSecretLen {
		jsonError(w, "client_secret too long", http.StatusBadRequest)
		return
	}
	if body.ClientSecret == "" && !eeg.HasSMTPOAuthClientSecret {
		jsonError(w, "client_secret is required", http.StatusBadRequest)
		return
	}
	if eeg.SMTPUser == "" || eeg.SMTPHost == "" || eeg.SMTPFrom == "" {
		jsonError(w, "smtp_host, smtp_user (the mailbox) and smtp_from must be set first", http.StatusBadRequest)
		return
	}
	// Expiry date: omitted/null = keep the stored one, "" = clear it.
	expires := eeg.SMTPOAuthSecretExpiresAt
	if body.SecretExpires != nil {
		expires = nil
		if *body.SecretExpires != "" {
			t, err := time.Parse("2006-01-02", *body.SecretExpires)
			if err != nil {
				jsonError(w, "client_secret_expires_at must be YYYY-MM-DD", http.StatusBadRequest)
				return
			}
			expires = &t
		}
	}
	var secret *string
	if body.ClientSecret != "" {
		secret = &body.ClientSecret
	}
	if err := h.eegRepo.SetSMTPOAuth(r.Context(), eeg.ID, invoice.SMTPAuthMicrosoftOAuth, body.TenantID, body.ClientID, secret, expires); err != nil {
		slog.Error("set smtp oauth", "eeg_id", eeg.ID, "error", err)
		jsonError(w, "failed to save settings", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"auth_mode": invoice.SMTPAuthMicrosoftOAuth})
}

// TestSMTPAuth handles POST /api/v1/eegs/{eegID}/smtp-auth/test: fetches a token and logs in
// to the SMTP server without sending a mail. The error text is shown to the admin so a
// misconfigured Exchange permission is diagnosable; it contains no secrets.
func (h *EEGHandler) TestSMTPAuth(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	cfg := invoice.SMTPConfigFromEEG(eeg)
	if cfg.Host == "" || cfg.Username == "" {
		jsonError(w, "smtp_host and smtp_user must be set", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		bs, err := invoice.NewBulkSender(cfg)
		if err == nil {
			bs.Close()
		}
		done <- result{err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			jsonOK(w, map[string]any{"ok": false, "error": res.err.Error()})
			return
		}
		jsonOK(w, map[string]any{"ok": true})
	case <-ctx.Done():
		jsonOK(w, map[string]any{"ok": false, "error": "timeout"})
	}
}
