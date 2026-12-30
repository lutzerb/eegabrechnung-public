package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
	"github.com/lutzerb/eegabrechnung/internal/netzbetreiber"
)

// Wiederanmeldung per Link: Hat der Netzbetreiber eine Anmeldung (EC_REQ_ONL) mit
// Code 188 "Teilnahmefaktor von 100 % würde überschritten" abgelehnt, bekommt das
// Mitglied eine Mail mit einem einmaligen Link. Nachdem es seine Teilnahmefaktoren in
// den anderen Gemeinschaften angepasst hat, löst der Knopf eine neue Anmeldung aus.

type reregistrationInfo struct {
	EEGName    string   `json:"eeg_name"`
	Zaehlpunkt string   `json:"zaehlpunkt"`
	Factor     *float64 `json:"participation_factor,omitempty"`
	Used       bool     `json:"used"`
	Attempt    int      `json:"attempt"`
	Reason     string   `json:"reason"` // participation_exceeded | opt_out
}

func reregistrationReason(codes []string) string {
	for _, c := range codes {
		if c == "188" {
			return "participation_exceeded"
		}
	}
	for _, c := range codes {
		if c == "184" {
			return "opt_out"
		}
	}
	return "participation_exceeded"
}

// loadReregistration resolves the token to the rejected process; writes the error response itself.
func (h *MemberPortalHandler) loadReregistration(w http.ResponseWriter, r *http.Request) (*domain.EDAProcess, int, bool) {
	token := chi.URLParam(r, "token")
	if len(token) < 20 || len(token) > 100 {
		jsonError(w, "Link ungültig.", http.StatusNotFound)
		return nil, 0, false
	}
	ri, err := h.edaProcRepo.FindByRetryToken(r.Context(), token)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			jsonError(w, "internal error", http.StatusInternalServerError)
			return nil, 0, false
		}
		jsonError(w, "Link ungültig.", http.StatusNotFound)
		return nil, 0, false
	}
	proc, err := h.edaProcRepo.GetByID(r.Context(), ri.ProcessID)
	if err != nil || proc.ProcessType != "EC_REQ_ONL" {
		jsonError(w, "Link ungültig.", http.StatusNotFound)
		return nil, 0, false
	}
	if ri.UsedAt != nil {
		jsonError(w, "Dieser Link wurde bereits verwendet. Eine neue Anmeldung wurde bereits ausgelöst.", http.StatusGone)
		return nil, 0, false
	}
	return proc, ri.Attempt, true
}

// GetReregistration returns what the confirmation page shows.
func (h *MemberPortalHandler) GetReregistration(w http.ResponseWriter, r *http.Request) {
	proc, attempt, ok := h.loadReregistration(w, r)
	if !ok {
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), proc.EegID)
	if err != nil {
		jsonError(w, "Link ungültig.", http.StatusNotFound)
		return
	}
	jsonOK(w, reregistrationInfo{
		EEGName: eeg.DisplayNameOrName(), Zaehlpunkt: proc.Zaehlpunkt,
		Factor: proc.ParticipationFactor, Attempt: attempt, Reason: reregistrationReason(proc.ResponseCodes),
	})
}

// PostReregistration starts the new EC_REQ_ONL for the rejected Zählpunkt.
func (h *MemberPortalHandler) PostReregistration(w http.ResponseWriter, r *http.Request) {
	proc, attempt, ok := h.loadReregistration(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	eeg, err := h.eegRepo.GetByIDInternal(ctx, proc.EegID)
	if err != nil || eeg.EdaMarktpartnerID == "" || eeg.IsDemo {
		jsonError(w, "Link ungültig.", http.StatusNotFound)
		return
	}
	if existing, err := h.edaProcRepo.GetActiveAnmeldung(ctx, proc.EegID, proc.Zaehlpunkt); err == nil && existing != nil && existing.ID != proc.ID {
		jsonError(w, "Für diesen Zählpunkt läuft bereits eine Anmeldung oder sie ist bereits bestätigt.", http.StatusConflict)
		return
	}
	netzbetreiberTo := eeg.EdaNetzbetreiberID
	if len(proc.Zaehlpunkt) >= 8 {
		resolved, found := netzbetreiber.ResolveRoutingID(proc.Zaehlpunkt)
		if !found {
			jsonError(w, "Die Anmeldung konnte nicht ausgelöst werden. Bitte wenden Sie sich an die Energiegemeinschaft.", http.StatusUnprocessableEntity)
			return
		}
		netzbetreiberTo = resolved
	}
	factor := 100.0
	if proc.ParticipationFactor != nil {
		factor = *proc.ParticipationFactor
	}
	// Das Mitglied darf für die neue Anmeldung einen anderen Faktor wählen.
	var body struct {
		ParticipationFactor *float64 `json:"participation_factor"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	}
	if body.ParticipationFactor != nil && reregistrationReason(proc.ResponseCodes) != "opt_out" {
		if *body.ParticipationFactor < 1 || *body.ParticipationFactor > 100 {
			jsonError(w, "Der Teilnahmefaktor muss zwischen 1 und 100 % liegen.", http.StatusBadRequest)
			return
		}
		factor = *body.ParticipationFactor
	}

	// Gültig ab: ursprüngliches Datum, wenn es noch im erlaubten Fenster liegt, sonst morgen.
	vienna, _ := time.LoadLocation("Europe/Vienna")
	t := time.Now().In(vienna).AddDate(0, 0, 1)
	tomorrow := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	validFrom := tomorrow
	if proc.ValidFrom != nil && !proc.ValidFrom.Before(tomorrow) && !proc.ValidFrom.After(tomorrow.AddDate(0, 0, 30)) {
		validFrom = *proc.ValidFrom
	}

	direction := proc.EnergyDirection
	if direction == "" {
		direction = "CONSUMPTION"
	}

	// Einmalig einlösen, bevor etwas angelegt wird (Doppelklick, parallele Aufrufe).
	claimed, err := h.edaProcRepo.ClaimRetry(ctx, proc.ID)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !claimed {
		jsonError(w, "Dieser Link wurde bereits verwendet. Eine neue Anmeldung wurde bereits ausgelöst.", http.StatusGone)
		return
	}
	fail := func(msg string, status int) {
		_ = h.edaProcRepo.ReleaseRetry(ctx, proc.ID)
		jsonError(w, msg, status)
	}

	convID := uuid.NewString()
	xmlBody, err := edaxml.BuildCMRequest(edaxml.CMRequestParams{
		From: eeg.EdaMarktpartnerID, To: netzbetreiberTo,
		MessageID: uuid.NewString(), ConversationID: convID, CMRequestID: uuid.NewString(),
		MeteringPoint: proc.Zaehlpunkt, ECID: eeg.GemeinschaftID,
		DateFrom: validFrom, ECPartFact: factor, EnergyDirection: direction,
	})
	if err != nil {
		fail(fmt.Sprintf("build XML: %v", err), http.StatusInternalServerError)
		return
	}
	now := time.Now()
	deadline := now.AddDate(0, 2, 0)
	np := &domain.EDAProcess{
		EegID: proc.EegID, MeterPointID: proc.MeterPointID, ProcessType: "EC_REQ_ONL",
		Status: "pending", ConversationID: convID, Zaehlpunkt: proc.Zaehlpunkt,
		ShareType: proc.ShareType, EnergyDirection: direction,
		InitiatedAt: now, DeadlineAt: &deadline, ValidFrom: &validFrom, ParticipationFactor: &factor,
	}
	if err := h.edaProcRepo.Create(ctx, np); err != nil {
		fail("internal error", http.StatusInternalServerError)
		return
	}
	_ = h.edaProcRepo.SetRetryAttempt(ctx, np.ID, attempt+1)
	if err := h.jobRepo.EnqueueEDA(ctx, "EC_REQ_ONL", eeg.EdaMarktpartnerID, netzbetreiberTo,
		eeg.GemeinschaftID, convID, xmlBody, np.ID, proc.EegID); err != nil {
		fail("internal error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"ok": true, "valid_from": validFrom.Format("2006-01-02")})
}
