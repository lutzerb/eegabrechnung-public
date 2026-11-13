package handler

// App-Schnittstelle Stufe 1: Daten je Mitglied für ein App-Backend. {ref} ist die
// member_ref aus resolve (members.id). Felder wie die gleichnamigen Portal-Endpunkte,
// gerechnet mit denselben Funktionen:
//
//   GET /api/v1/app-backend/members/{ref}/open-balance
//   GET /api/v1/app-backend/members/{ref}/load-peaks
//   GET /api/v1/app-backend/members/{ref}/load-peaks/detail?meter_point_id=&month=YYYY-MM
//   GET /api/v1/app-backend/members/{ref}/invoices/{invoiceID}/pdf-url
//
// Ein Mitglied einer anderen Organisation gibt dieselbe 404 wie eine unbekannte
// member_ref (mit Logeintrag), damit sich fremde IDs nicht prüfen lassen. Datenbankfehler
// sind 500 mit Logeintrag. Lastspitze nur, wenn die EEG den Tab „Lastspitze“ eingeschaltet
// hat (sonst 404). Je Backend höchstens 300 Abfragen pro Minute.
//
// Vertrauensmodell: Das Backend ist vertrauenswürdig und darf jedes Mitglied seiner
// Organisation abfragen; {ref} ist an keine Sitzung gebunden (die Sitzungen führt das
// Backend). Ausgetretene Mitglieder (INACTIVE) bekommen keine neue Anmeldung (resolve),
// ihre Daten bleiben aber abrufbar wie im Portal, das nach dem Austritt den offenen
// Betrag bis zur Schlussabrechnung zeigt; wann eine App-Sitzung endet, entscheidet das
// Backend.

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// appBackendMemberStatus decides the response for a member lookup by an app backend:
// 200 for a member of the backend's organization, 404 for an unknown member or one of
// another organization, 500 for a lookup error.
func appBackendMemberStatus(b *repository.AppBackend, member *domain.Member, memberErr error, eeg *domain.EEG, eegErr error) int {
	switch {
	case errors.Is(memberErr, pgx.ErrNoRows):
		return http.StatusNotFound
	case memberErr != nil || member == nil:
		return http.StatusInternalServerError
	case eegErr != nil || eeg == nil:
		return http.StatusInternalServerError
	case b == nil || eeg.OrganizationID != b.OrganizationID:
		return http.StatusNotFound
	}
	return http.StatusOK
}

// appBackendMember resolves {ref} to member and EEG and checks the backend's
// organization and limit. Writes the error response and returns false on failure.
func (h *MemberPortalHandler) appBackendMember(w http.ResponseWriter, r *http.Request) (memberID, eegID uuid.UUID, ok bool) {
	b := appBackendFromContext(r.Context())
	ref, err := uuid.Parse(chi.URLParam(r, "ref"))
	if err != nil {
		jsonError(w, "invalid member_ref", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, false
	}
	if b != nil && h.appBackendLimits.DataPerBackend != nil && !h.appBackendLimits.DataPerBackend.Allow(b.ID.String()) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "rate limit exceeded", http.StatusTooManyRequests)
		return uuid.Nil, uuid.Nil, false
	}
	member, memberErr := h.memberRepo.GetByID(r.Context(), ref)
	var (
		eeg    *domain.EEG
		eegErr error
	)
	if memberErr == nil && member != nil {
		eeg, eegErr = h.eegRepo.GetByIDInternal(r.Context(), member.EegID)
	}
	switch appBackendMemberStatus(b, member, memberErr, eeg, eegErr) {
	case http.StatusOK:
		return member.ID, member.EegID, true
	case http.StatusInternalServerError:
		slog.Error("app backend: member lookup failed", "app_backend_id", backendID(b), "member_ref", ref,
			"error", errors.Join(memberErr, eegErr))
		jsonError(w, "query error", http.StatusInternalServerError)
	default:
		if eeg != nil {
			slog.Warn("app backend: member of another organization", "app_backend_id", backendID(b), "member_ref", ref)
		}
		jsonError(w, "not found", http.StatusNotFound)
	}
	return uuid.Nil, uuid.Nil, false
}

func backendID(b *repository.AppBackend) string {
	if b == nil {
		return ""
	}
	return b.ID.String()
}

// AppBackendOpenBalance handles GET /api/v1/app-backend/members/{ref}/open-balance.
func (h *MemberPortalHandler) AppBackendOpenBalance(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.appBackendMember(w, r)
	if !ok {
		return
	}
	resp, err := h.computeOpenBalance(r.Context(), memberID, eegID)
	if err != nil {
		slog.Error("app backend: open balance failed", "error", err, "member_ref", memberID, "eeg_id", eegID)
		jsonError(w, "calculation error", http.StatusInternalServerError)
		return
	}
	writeOpenBalance(w, resp)
}

// AppBackendLoadPeaks handles GET /api/v1/app-backend/members/{ref}/load-peaks.
func (h *MemberPortalHandler) AppBackendLoadPeaks(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.appBackendMember(w, r)
	if !ok {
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

// AppBackendLoadPeakDetail handles GET /api/v1/app-backend/members/{ref}/load-peaks/detail.
func (h *MemberPortalHandler) AppBackendLoadPeakDetail(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.appBackendMember(w, r)
	if !ok {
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

// AppBackendInvoicePDFURL handles GET /api/v1/app-backend/members/{ref}/invoices/{invoiceID}/pdf-url
// → {url, expires_in}: a signed link to the member's own invoice PDF, valid 120 s.
// 404 if the invoice does not belong to the member or has no PDF, 503 without
// APP_INVOICE_URL_SIGNING_KEY.
func (h *MemberPortalHandler) AppBackendInvoicePDFURL(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.appBackendMember(w, r)
	if !ok {
		return
	}
	if h.appConnect.InvoiceURLKey == "" {
		jsonError(w, "signed invoice links not configured", http.StatusServiceUnavailable)
		return
	}
	invID, err := uuid.Parse(chi.URLParam(r, "invoiceID"))
	if err != nil {
		jsonError(w, "invalid invoice ID", http.StatusBadRequest)
		return
	}
	inv, err := h.invoiceRepo.GetByID(r.Context(), invID)
	if err != nil || !appInvoiceServable(inv) || inv.MemberID != memberID {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil || eeg == nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	link, ok := signedInvoiceURL(eeg.PortalBaseURL, h.appConnect.InvoiceURLKey, invID, time.Now())
	if !ok {
		jsonError(w, "portal address of the organization not configured", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]any{"url": link, "expires_in": int(appInvoiceURLTTL.Seconds())})
}
