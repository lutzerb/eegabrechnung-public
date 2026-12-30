package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/lutzerb/eegabrechnung/internal/eda/responsecodes"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"time"
	"unicode/utf8"
	_ "time/tzdata"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/netzbetreiber"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// MemberPortalHandler handles the member self-service portal endpoints.
type MemberPortalHandler struct {
	portalRepo     *repository.MemberPortalRepository
	memberRepo     *repository.MemberRepository
	meterPointRepo *repository.MeterPointRepository
	participRepo   *repository.ParticipationRepository
	readingRepo    *repository.ReadingRepository
	invoiceRepo    *repository.InvoiceRepository
	eegRepo        *repository.EEGRepository
	orgRepo        *repository.OrganizationRepository
	edaProcRepo    *repository.EDAProcessRepository
	jobRepo        *repository.JobRepository
	emailLogRepo   *repository.EmailLogRepository
	reportRepo     *repository.ReportRepository

	// Billing for the "bisher offener Betrag" card (SetBillingService).
	billingSvc openBalanceBiller

	// Per-member limit for portal extension tokens (SetPortalExtensionTokenLimit).
	extensionTokenLimit portalKeyLimiter
	// Tab „App verbinden“ (SetAppConnect); Standard: aus.
	appConnect AppConnectConfig
	// Per-member limit for new QR codes (SetAppConnectLimit).
	appConnectLimit portalKeyLimiter

	// Angebundene App-Backends und ihre Grenzen (SetAppBackends).
	appBackends      *repository.AppBackendRepository
	appBackendLimits AppBackendLimits
	appLoginMails    chan appLoginMail

	// Rückrufe an das App-Backend (SetAppCallbackPolicy).
	appCallbackPolicy AppCallbackPolicy
	appCallbackClient *http.Client
	// Grenze für den öffentlichen PDF-Link je Rechnung (SetAppInvoicePDFLimit).
	appInvoicePDFLimit appKeyLimiter
}

// NewMemberPortalHandler creates a MemberPortalHandler.
func NewMemberPortalHandler(
	portalRepo *repository.MemberPortalRepository,
	memberRepo *repository.MemberRepository,
	meterPointRepo *repository.MeterPointRepository,
	participRepo *repository.ParticipationRepository,
	readingRepo *repository.ReadingRepository,
	invoiceRepo *repository.InvoiceRepository,
	eegRepo *repository.EEGRepository,
	orgRepo *repository.OrganizationRepository,
	edaProcRepo *repository.EDAProcessRepository,
	jobRepo *repository.JobRepository,
	emailLogRepo *repository.EmailLogRepository,
	reportRepo *repository.ReportRepository,
) *MemberPortalHandler {
	return &MemberPortalHandler{
		portalRepo:     portalRepo,
		memberRepo:     memberRepo,
		meterPointRepo: meterPointRepo,
		participRepo:   participRepo,
		readingRepo:    readingRepo,
		invoiceRepo:    invoiceRepo,
		eegRepo:        eegRepo,
		orgRepo:        orgRepo,
		edaProcRepo:    edaProcRepo,
		jobRepo:        jobRepo,
		emailLogRepo:   emailLogRepo,
		reportRepo:     reportRepo,
	}
}

// resolveTenantOrg resolves the organization for the domain the browser used, from
// the X-Tenant-Host header set by the Next.js proxy (the Go API's own inbound Host
// header always reflects the internal Docker service name, not the original public
// domain). Unknown/missing host is a hard failure — never fall back to searching
// across all organizations, or member-email lookups leak across tenants.
func (h *MemberPortalHandler) resolveTenantOrg(r *http.Request) (uuid.UUID, error) {
	host := r.Header.Get("X-Tenant-Host")
	if host == "" {
		return uuid.Nil, fmt.Errorf("missing X-Tenant-Host header")
	}
	return h.orgRepo.GetOrgIDByHost(r.Context(), host)
}

// RequestLink handles POST /api/v1/public/portal/request-link
// Body: {"email": "...", "eeg_id": "..."} — eeg_id is optional.
// If eeg_id is omitted and the email matches multiple EEGs, the alphabetically-first
// one (by EEG name) is picked automatically — the member can switch to any other
// matching EEG from inside the portal after logging in (see SwitchEEG). Always
// returns HTTP 200.
//
//	@Summary		Request a magic login link for the member portal
//	@Description	Looks up the member by email (and optionally eeg_id) and sends a magic login link by email. If the email is associated with multiple EEGs and no eeg_id is given, the alphabetically-first EEG is used automatically; the member can switch EEGs from inside the portal afterwards. Always returns HTTP 200 to avoid email enumeration.
//	@Tags			Mitgliederportal
//	@Accept			json
//	@Produce		json
//	@Param			body	body		object{email=string,eeg_id=string}	true	"Member email and optional EEG ID"
//	@Success		200		{object}	map[string]interface{}
//	@Failure		400		{object}	map[string]string
//	@Router			/public/portal/request-link [post]
func (h *MemberPortalHandler) RequestLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
		EegID string `json:"eeg_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Email == "" {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}

	orgID, err := h.resolveTenantOrg(r)
	if err != nil {
		jsonError(w, "unknown domain", http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	// --- Case: specific EEG selected by the user ---
	if req.EegID != "" {
		eegID, err := uuid.Parse(req.EegID)
		if err != nil {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		member, err := h.portalRepo.FindMemberByEmailAndEEG(r.Context(), req.Email, eegID, orgID)
		if err != nil || member == nil {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		token, err := h.portalRepo.CreateLinkSession(r.Context(), member.ID, member.EegID)
		if err != nil {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		eeg, _ := h.eegRepo.GetByIDInternal(r.Context(), eegID)
		if eeg != nil && !eeg.IsDemo {
			portalLink := fmt.Sprintf("%s/portal/%s", eeg.PortalBaseURL, token)
			go h.sendPortalLinkEmail(eegID, member.Email, member.FullName(), portalLink)
		}
		w.Write([]byte(`{"ok":true}`))
		return
	}

	// --- Case: no EEG specified — look up all matching members ---
	choices, err := h.portalRepo.FindMembersByEmail(r.Context(), req.Email, orgID)
	if err != nil || len(choices) == 0 {
		w.Write([]byte(`{"ok":true}`))
		return
	}

	// One or more matches → send the link for the alphabetically-first EEG
	// (FindMembersByEmail orders by e.name). The member can switch to any of
	// their other EEGs from inside the portal after logging in.
	c := choices[0]
	token, err := h.portalRepo.CreateLinkSession(r.Context(), c.MemberID, c.EegID)
	if err != nil {
		w.Write([]byte(`{"ok":true}`))
		return
	}
	if !c.IsDemo {
		portalLink := fmt.Sprintf("%s/portal/%s", c.PortalBaseURL, token)
		go h.sendPortalLinkEmail(c.EegID, c.Email, c.FullName(), portalLink)
	}
	w.Write([]byte(`{"ok":true}`))
}

func (h *MemberPortalHandler) sendPortalLinkEmail(eegID uuid.UUID, toEmail, name, link string) {
	eeg, err := h.eegRepo.GetByIDInternal(context.Background(), eegID)
	if err != nil || eeg == nil || eeg.SMTPHost == "" {
		slog.Error("sendPortalLinkEmail: EEG SMTP not configured", "eeg_id", eegID)
		return
	}
	sig := h.mailSignature(eeg.ID)

	fullName := strings.TrimSpace(name)
	if fullName == "" {
		fullName = "Mitglied"
	}
	subject := "Ihr Mitglieder-Portal Login-Link"
	body := fmt.Sprintf(`Sehr geehrte/r %s,

Sie haben einen Zugangslink für Ihr Mitglieder-Portal angefordert.

Klicken Sie auf den folgenden Link um sich einzuloggen:

%s

Dieser Link ist 30 Minuten gültig und kann nur einmal verwendet werden.

Falls Sie keinen Login-Link angefordert haben, können Sie diese E-Mail ignorieren.

Mit freundlichen Grüßen
%s

--
Dieser Link läuft in 30 Minuten ab.`, fullName, link, sig)

	msg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), toEmail, subject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		body)

	cfg := invoice.SMTPConfigFromEEG(eeg)
	if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "portal_link", toEmail, subject, nil, nil, msg); err != nil {
		slog.Error("sendPortalLinkEmail: failed to send", "error", err, "to", toEmail)
	}
}

// ExchangeToken handles POST /api/v1/public/portal/exchange
// Body: {"token": "..."}
// Returns: {"session_token": "...", "member_id": "...", "eeg_id": "..."}
//
//	@Summary		Exchange magic link token for a portal session
//	@Description	Exchanges a one-time magic link token (from the login email) for a long-lived session token. The session token must be passed as X-Portal-Session header on subsequent portal requests.
//	@Tags			Mitgliederportal
//	@Accept			json
//	@Produce		json
//	@Param			body	body		object{token=string}	true	"One-time magic link token"
//	@Success		200		{object}	map[string]string	"session_token, member_id, eeg_id"
//	@Failure		400		{object}	map[string]string
//	@Failure		401		{object}	map[string]string	"Link invalid or expired"
//	@Router			/public/portal/exchange [post]
func (h *MemberPortalHandler) ExchangeToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}

	sessionToken, memberID, eegID, err := h.portalRepo.ExchangeLinkToken(r.Context(), req.Token)
	if err != nil {
		jsonError(w, "Link ungültig oder abgelaufen.", http.StatusUnauthorized)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"session_token": sessionToken,
		"member_id":     memberID.String(),
		"eeg_id":        eegID.String(),
	})
}

// LoginPassword handles POST /api/v1/public/portal/login-password
// Body: {"email": "...", "password": "...", "eeg_id": "..."} — eeg_id is optional.
// Password is checked against member_portal_credentials, which is keyed by email
// (not member_id), so one password unlocks every EEG membership sharing that email.
// If the email has more than one active membership and no eeg_id was given, the
// alphabetically-first one (by EEG name) is picked automatically; the member can
// switch to any of their other EEGs from inside the portal afterwards (see
// SwitchEEG). On success, returns the same shape as ExchangeToken.
func (h *MemberPortalHandler) LoginPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		EegID    string `json:"eeg_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Email == "" || req.Password == "" {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}

	const invalidMsg = "E-Mail oder Passwort ungültig."

	orgID, err := h.resolveTenantOrg(r)
	if err != nil {
		jsonError(w, "unknown domain", http.StatusBadRequest)
		return
	}

	hash, err := h.portalRepo.FindPasswordHash(r.Context(), req.Email)
	if err != nil || hash == "" || !auth.CheckPassword(hash, req.Password) {
		jsonError(w, invalidMsg, http.StatusUnauthorized)
		return
	}

	choices, err := h.portalRepo.FindMembersByEmail(r.Context(), req.Email, orgID)
	if err != nil || len(choices) == 0 {
		jsonError(w, invalidMsg, http.StatusUnauthorized)
		return
	}

	var chosen *repository.PortalMemberChoice
	if req.EegID != "" {
		eegID, err := uuid.Parse(req.EegID)
		if err != nil {
			jsonError(w, invalidMsg, http.StatusUnauthorized)
			return
		}
		for i := range choices {
			if choices[i].EegID == eegID {
				chosen = &choices[i]
				break
			}
		}
		if chosen == nil {
			jsonError(w, invalidMsg, http.StatusUnauthorized)
			return
		}
	} else {
		// No EEG specified — pick the alphabetically-first match (choices is
		// ordered by e.name). The member can switch EEGs from inside the
		// portal after logging in.
		chosen = &choices[0]
	}

	sessionToken, err := h.portalRepo.CreateSessionForMember(r.Context(), chosen.MemberID, chosen.EegID)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"session_token": sessionToken,
		"member_id":     chosen.MemberID.String(),
		"eeg_id":        chosen.EegID.String(),
	})
}

// portalAuth is a helper that validates the X-Portal-Session header and returns member/eeg IDs.
func (h *MemberPortalHandler) portalAuth(r *http.Request) (memberID, eegID uuid.UUID, ok bool) {
	token := r.Header.Get("X-Portal-Session")
	if token == "" {
		return uuid.Nil, uuid.Nil, false
	}
	mID, eID, err := h.portalRepo.FindBySessionToken(r.Context(), token)
	if err != nil {
		return uuid.Nil, uuid.Nil, false
	}
	return mID, eID, true
}

// Logout handles POST /api/v1/public/portal/logout
//
//	@Summary		End the current portal session
//	@Description	Invalidates the session token on the server. Always answers 204, also for unknown or expired tokens.
//	@Tags			Mitgliederportal
//	@Param			X-Portal-Session	header	string	true	"Portal session token"
//	@Success		204
//	@Router			/public/portal/logout [post]
func (h *MemberPortalHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if token := r.Header.Get("X-Portal-Session"); token != "" {
		if err := h.portalRepo.EndSession(r.Context(), token); err != nil {
			slog.Error("portal logout failed", "error", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListMyEEGs handles GET /api/v1/public/portal/eegs
//
//	@Summary		List the EEGs reachable from the current portal session
//	@Description	Returns every active EEG membership sharing the current session's member email, within the same organization — the set of EEGs the member can switch to.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Success		200					{array}		object{eeg_id=string,eeg_name=string}
//	@Failure		401					{object}	map[string]string
//	@Router			/public/portal/eegs [get]
func (h *MemberPortalHandler) ListMyEEGs(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	orgID, err := h.resolveTenantOrg(r)
	if err != nil {
		jsonError(w, "unknown domain", http.StatusBadRequest)
		return
	}
	choices, err := h.portalRepo.FindMembersByEmail(r.Context(), member.Email, orgID)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}

	type eegItem struct {
		EegID   string `json:"eeg_id"`
		EegName string `json:"eeg_name"`
	}
	items := make([]eegItem, len(choices))
	for i, c := range choices {
		items[i] = eegItem{EegID: c.EegID.String(), EegName: c.EegName}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(items)
}

// SwitchEEG handles POST /api/v1/public/portal/switch-eeg
// Body: {"eeg_id": "..."}
// Mints a fresh session for another EEG membership sharing the current session's
// member email, without requiring a new magic-link/password round trip — the
// current session already proved the email's identity. The target eeg_id is only
// ever validated against FindMembersByEmail for the CURRENT session's own email and
// organization, never against client-supplied input, so a session can't be used to
// pivot to an unrelated member/EEG.
//
//	@Summary		Switch the active EEG for the current portal session
//	@Description	Issues a new session token scoped to a different EEG membership sharing the current session's member email. Returns the same shape as exchange/login-password.
//	@Tags			Mitgliederportal
//	@Accept			json
//	@Produce		json
//	@Param			X-Portal-Session	header		string					true	"Portal session token"
//	@Param			body				body		object{eeg_id=string}	true	"Target EEG ID"
//	@Success		200					{object}	map[string]string		"session_token, member_id, eeg_id"
//	@Failure		400					{object}	map[string]string
//	@Failure		401					{object}	map[string]string
//	@Failure		403					{object}	map[string]string	"eeg_id is not one of the session email's own memberships"
//	@Router			/public/portal/switch-eeg [post]
func (h *MemberPortalHandler) SwitchEEG(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		EegID string `json:"eeg_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	targetEEG, err := uuid.Parse(req.EegID)
	if err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}

	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	orgID, err := h.resolveTenantOrg(r)
	if err != nil {
		jsonError(w, "unknown domain", http.StatusBadRequest)
		return
	}

	choices, err := h.portalRepo.FindMembersByEmail(r.Context(), member.Email, orgID)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	var chosen *repository.PortalMemberChoice
	for i := range choices {
		if choices[i].EegID == targetEEG {
			chosen = &choices[i]
			break
		}
	}
	if chosen == nil {
		jsonError(w, "unauthorized", http.StatusForbidden)
		return
	}

	sessionToken, err := h.portalRepo.CreateSessionForMember(r.Context(), chosen.MemberID, chosen.EegID)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"session_token": sessionToken,
		"member_id":     chosen.MemberID.String(),
		"eeg_id":        chosen.EegID.String(),
	})
}

// GetMe handles GET /api/v1/public/portal/me
//
//	@Summary		Get authenticated member's profile and EEG info
//	@Description	Returns the member record and associated EEG details for the portal session identified by the X-Portal-Session header.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Success		200					{object}	map[string]interface{}	"member and eeg fields"
//	@Failure		401					{object}	map[string]string
//	@Failure		404					{object}	map[string]string
//	@Router			/public/portal/me [get]
func (h *MemberPortalHandler) GetMe(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	hasPassword, err := h.portalRepo.HasPassword(r.Context(), member.Email)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"member":       member,
		"eeg":          eeg,
		"has_password": hasPassword,
	})
}

// GetEnergy handles GET /api/v1/public/portal/energy
//
//	@Summary		Get member's monthly energy data
//	@Description	Returns monthly energy readings aggregated for the authenticated member. Requires a valid X-Portal-Session header.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Success		200					{array}		interface{}
//	@Failure		401					{object}	map[string]string
//	@Failure		500					{object}	map[string]string
//	@Router			/public/portal/energy [get]
var validPortalGranularities = map[string]bool{
	"year": true, "month": true, "day": true, "15min": true,
}

func (h *MemberPortalHandler) GetEnergy(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	h.writeMemberEnergy(w, r, memberID)
}

// writeMemberEnergy answers an energy query (from, to, granularity, include_l3) for one
// member; shared by the portal and the app-backend endpoint.
func (h *MemberPortalHandler) writeMemberEnergy(w http.ResponseWriter, r *http.Request, memberID uuid.UUID) {
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	granularity := r.URL.Query().Get("granularity")

	// No params → legacy monthly default (server-side initial render)
	if fromStr == "" || toStr == "" || granularity == "" {
		rows, err := h.readingRepo.GetMemberMonthlyEnergy(r.Context(), memberID)
		if err != nil {
			jsonError(w, "query error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(rows)
		return
	}

	if !validPortalGranularities[granularity] {
		jsonError(w, "invalid granularity: must be year, month, day or 15min", http.StatusBadRequest)
		return
	}
	from, err := time.Parse("2006-01-02", fromStr)
	if err != nil {
		jsonError(w, "invalid from date (YYYY-MM-DD)", http.StatusBadRequest)
		return
	}
	to, err := time.Parse("2006-01-02", toStr)
	if err != nil {
		jsonError(w, "invalid to date (YYYY-MM-DD)", http.StatusBadRequest)
		return
	}

	// Row-cap: prevent accidental huge queries
	diff := to.Sub(from)
	if granularity == "15min" && diff > 7*24*time.Hour {
		jsonError(w, "15min granularity: max range is 7 days", http.StatusBadRequest)
		return
	}
	if granularity == "day" && diff > 366*24*time.Hour {
		jsonError(w, "day granularity: max range is 366 days", http.StatusBadRequest)
		return
	}

	includeL3 := r.URL.Query().Get("include_l3") == "true"
	rows, err := h.readingRepo.GetMemberEnergy(r.Context(), memberID, from, to, granularity, includeL3)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rows)
}

var validCommunityGranularities = map[string]bool{
	"year": true, "quarter": true, "month": true, "day": true, "15min": true,
}

// GetCommunityEnergy handles GET /api/v1/public/portal/community-energy
//
//	@Summary		Get EEG-wide community energy summary for the portal
//	@Description	Returns EEG-wide aggregated energy readings (Gesamterzeugung, Bezug EEG, Restbedarf etc.), scoped to the authenticated member's own EEG. Requires the EEG's portal_show_community_stats flag to be enabled; returns 403 otherwise.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header	string	true	"Portal session token"
//	@Param			from				query	string	true	"Start date (YYYY-MM-DD)"
//	@Param			to					query	string	true	"End date (YYYY-MM-DD, exclusive)"
//	@Param			granularity			query	string	false	"year, quarter, month, day, or 15min (default: month)"
//	@Success		200					{array}		domain.EnergySummaryRow
//	@Failure		401					{object}	map[string]string
//	@Failure		403					{object}	map[string]string
//	@Router			/public/portal/community-energy [get]
func (h *MemberPortalHandler) GetCommunityEnergy(w http.ResponseWriter, r *http.Request) {
	_, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	h.writeCommunityEnergy(w, r, eegID)
}

// writeCommunityEnergy answers the EEG-wide energy query (only with
// portal_show_community_stats); shared by the portal and the app-backend endpoint.
func (h *MemberPortalHandler) writeCommunityEnergy(w http.ResponseWriter, r *http.Request, eegID uuid.UUID) {
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil || eeg == nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	// Server-side enforcement — unlike portal_show_full_energy, which today is only
	// enforced client-side. Community-wide data is more sensitive (aggregate behavior
	// of other members) and must not leak via a direct API call even when the flag is
	// off in the UI.
	if !eeg.PortalShowCommunityStats {
		jsonError(w, "community statistics are not enabled for this EEG", http.StatusForbidden)
		return
	}

	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	if fromStr == "" || toStr == "" {
		jsonError(w, "from and to are required", http.StatusBadRequest)
		return
	}
	from, err := time.Parse("2006-01-02", fromStr)
	if err != nil {
		jsonError(w, "invalid from date (YYYY-MM-DD)", http.StatusBadRequest)
		return
	}
	to, err := time.Parse("2006-01-02", toStr)
	if err != nil {
		jsonError(w, "invalid to date (YYYY-MM-DD)", http.StatusBadRequest)
		return
	}

	granularity := r.URL.Query().Get("granularity")
	if !validCommunityGranularities[granularity] {
		granularity = "month"
	}
	if granularity == "day" && to.Sub(from) > 366*24*time.Hour {
		jsonError(w, "day granularity: max range is 366 days", http.StatusBadRequest)
		return
	}
	if granularity == "15min" && to.Sub(from) > 7*24*time.Hour {
		jsonError(w, "15min granularity: max range is 7 days", http.StatusBadRequest)
		return
	}

	rows, err := h.reportRepo.EnergySummary(r.Context(), eegID, from, to, granularity, nil, nil, false)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	if rows == nil {
		rows = []domain.EnergySummaryRow{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rows)
}

// GetInvoices handles GET /api/v1/public/portal/invoices
//
//	@Summary		Get member's invoices
//	@Description	Returns all invoices for the authenticated member. Requires a valid X-Portal-Session header.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Success		200					{array}		domain.Invoice
//	@Failure		401					{object}	map[string]string
//	@Failure		500					{object}	map[string]string
//	@Router			/public/portal/invoices [get]
func (h *MemberPortalHandler) GetInvoices(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	h.writeMemberInvoices(w, r, memberID, eegID)
}

// writeMemberInvoices lists the member's invoices (without drafts and cancelled ones);
// shared by the portal and the app-backend endpoint.
func (h *MemberPortalHandler) writeMemberInvoices(w http.ResponseWriter, r *http.Request, memberID, eegID uuid.UUID) {
	invs, err := h.invoiceRepo.ListByMember(r.Context(), eegID, memberID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if invs == nil {
		w.Write([]byte("[]"))
		return
	}
	json.NewEncoder(w).Encode(invs)
}

// GetInvoicePDF handles GET /api/v1/public/portal/invoices/{invoiceID}/pdf
//
//	@Summary		Download invoice PDF
//	@Description	Streams the PDF file for the given invoice. The invoice must belong to the member identified by the X-Portal-Session header. Returns 404 if the PDF has not yet been generated.
//	@Tags			Mitgliederportal
//	@Produce		application/pdf
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Param			invoiceID			path		string	true	"Invoice UUID"
//	@Success		200					{file}		binary
//	@Failure		400					{object}	map[string]string
//	@Failure		401					{object}	map[string]string
//	@Failure		404					{object}	map[string]string
//	@Router			/public/portal/invoices/{invoiceID}/pdf [get]
func (h *MemberPortalHandler) GetInvoicePDF(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	invoiceIDStr := chi.URLParam(r, "invoiceID")
	invoiceID, err := uuid.Parse(invoiceIDStr)
	if err != nil {
		jsonError(w, "invalid invoice ID", http.StatusBadRequest)
		return
	}

	// Load invoice and verify ownership
	inv, err := h.invoiceRepo.GetByID(r.Context(), invoiceID)
	if err != nil || inv.MemberID != memberID {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}

	if inv.PdfPath == "" {
		jsonError(w, "PDF not available", http.StatusNotFound)
		return
	}

	f, err := os.Open(inv.PdfPath)
	if err != nil {
		jsonError(w, "PDF not found", http.StatusNotFound)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="Rechnung_%s.pdf"`, invoiceIDStr[:8]))
	io.Copy(w, f)
}

// portalMeterPoint is the meter point view returned to the member portal.
type portalMeterPoint struct {
	ID                  uuid.UUID `json:"id"`
	Zaehlpunkt          string    `json:"zaehlpunkt"`
	Anlagenname         string    `json:"anlagenname,omitempty"`
	Direction           string    `json:"direction"`
	Status              string    `json:"status"`
	ParticipationFactor float64   `json:"participation_factor"`
	// FactorChange is the state of the latest requested Teilnahmefaktor-Änderung;
	// only filled by GetMeterPoints (member portal), nil when nothing is relevant.
	FactorChange *portalFactorChange `json:"factor_change,omitempty"`
	// FactorChangeBlocked is set (GetMeterPoints only) when no Teilnahmefaktor-Änderung can be
	// requested yet because the Anmeldung of this Zählpunkt is not confirmed; it explains why.
	FactorChangeBlocked string `json:"factor_change_blocked,omitempty"`
}

// factorChangeBlockedReason returns why a Teilnahmefaktor-Änderung is not possible for a
// Zählpunkt whose latest Anmeldung (EC_REQ_ONL) has the given status, or "" if it is.
// The Netzbetreiber rejects such a change with code 189 ("Zählpunkt ist der Gemeinschafts-ID
// nicht zugeordnet") as long as the registration is not confirmed. nil = no registration
// process on record (e.g. registered before the EDA flow existed): not blocked.
func factorChangeBlockedReason(anmeldungStatus *string) string {
	if anmeldungStatus == nil {
		return ""
	}
	switch *anmeldungStatus {
	case "confirmed", "completed":
		return ""
	case "rejected", "error":
		return "Die Anmeldung dieses Zählpunkts wurde vom Netzbetreiber abgelehnt. Eine Änderung des Teilnahmefaktors ist erst nach erfolgreicher Anmeldung möglich. Bitte folgen Sie dem Link in der E-Mail zur Anmeldung oder wenden Sie sich an Ihre Energiegemeinschaft."
	default:
		return "Die Anmeldung dieses Zählpunkts ist noch nicht abgeschlossen. Eine Änderung des Teilnahmefaktors ist erst danach möglich."
	}
}

// portalFactorChange describes a requested Teilnahmefaktor-Änderung for the member portal.
// Status: "in_progress" (not yet answered by the Netzbetreiber), "failed" (rejected or
// error — the factor stays unchanged) or "completed" (confirmed, shown for a few days).
type portalFactorChange struct {
	Status          string     `json:"status"`
	RequestedFactor *float64   `json:"requested_factor,omitempty"`
	RequestedAt     time.Time  `json:"requested_at"`
	ValidFrom       *time.Time `json:"valid_from,omitempty"`
	Reasons         []string   `json:"reasons,omitempty"`
}

// portalFactorChangeFor maps an EC_PRTFACT_CHG process to what the member should see,
// or nil if it is no longer relevant (failed > 30 days ago, completed > 7 days ago).
func portalFactorChangeFor(p domain.EDAProcess, now time.Time) *portalFactorChange {
	fc := &portalFactorChange{RequestedFactor: p.ParticipationFactor, RequestedAt: p.InitiatedAt, ValidFrom: p.ValidFrom}
	switch p.Status {
	case "error", "rejected":
		if now.Sub(p.InitiatedAt) > 30*24*time.Hour {
			return nil
		}
		fc.Status = "failed"
		for _, c := range responsecodes.Parse(p.ErrorMsg) {
			fc.Reasons = append(fc.Reasons, c.Label)
		}
	case "completed":
		at := p.InitiatedAt
		if p.CompletedAt != nil {
			at = *p.CompletedAt
		}
		if now.Sub(at) > 7*24*time.Hour {
			return nil
		}
		fc.Status = "completed"
	default: // pending, sent, first_confirmed, confirmed
		fc.Status = "in_progress"
	}
	return fc
}

// GetReferral handles GET /api/v1/public/portal/referral
//
// Returns the member's personal "Mitglieder werben Mitglieder" invite link
// (lazily generating a referral code on first use) plus the EEG's current
// referral bonus amount, for display in the portal's "Mitglieder werben" section.
func (h *MemberPortalHandler) GetReferral(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID); err == nil && !eeg.ReferralEnabled {
		jsonOK(w, map[string]any{"enabled": false})
		return
	}

	code, err := h.memberRepo.GetOrCreateReferralCode(r.Context(), memberID)
	if err != nil {
		slog.Error("failed to get/create referral code", "error", err, "member_id", memberID)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		jsonError(w, "EEG not found", http.StatusNotFound)
		return
	}

	jsonOK(w, map[string]any{
		"enabled":   true,
		"code":      code,
		"share_url": fmt.Sprintf("%s/onboarding/%s?ref=%s", eeg.PortalBaseURL, eegID, code),
		"bonus_eur": eeg.ReferralBonusEur,
	})
}

// GetMeterPoints handles GET /api/v1/public/portal/meter-points
func (h *MemberPortalHandler) GetMeterPoints(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	result, err := h.memberMeterPoints(r.Context(), memberID, eegID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	// Status of requested Teilnahmefaktor-Änderungen; best effort — the list itself
	// must still work if this lookup fails.
	zps := make([]string, 0, len(result))
	for _, mp := range result {
		zps = append(zps, mp.Zaehlpunkt)
	}
	ids := make([]uuid.UUID, 0, len(result))
	for _, mp := range result {
		ids = append(ids, mp.ID)
	}
	if st, err := h.meterPointRepo.GetEDAStatusByMeterPoints(r.Context(), ids); err != nil {
		slog.Warn("portal: anmeldung status lookup failed", "error", err)
	} else {
		for i := range result {
			result[i].FactorChangeBlocked = factorChangeBlockedReason(st[result[i].ID].AnmeldungStatus)
		}
	}
	if procs, err := h.edaProcRepo.LatestFactorChangesByZaehlpunkt(r.Context(), eegID, zps); err != nil {
		slog.Warn("portal: factor change status lookup failed", "error", err)
	} else {
		now := time.Now()
		for i := range result {
			if p, ok := procs[result[i].Zaehlpunkt]; ok {
				result[i].FactorChange = portalFactorChangeFor(p, now)
			}
		}
	}
	jsonOK(w, result)
}

// memberMeterPoints returns the member's meter points with today's participation factor;
// shared by the portal and the app-backend endpoint.
func (h *MemberPortalHandler) memberMeterPoints(ctx context.Context, memberID, eegID uuid.UUID) ([]portalMeterPoint, error) {
	mps, err := h.meterPointRepo.ListByMember(ctx, memberID)
	if err != nil {
		return nil, err
	}
	result := make([]portalMeterPoint, 0, len(mps))
	today := time.Now().UTC()
	for _, mp := range mps {
		factor := 100.0
		if p, err := h.participRepo.GetActiveForPeriod(ctx, eegID, mp.ID, today); err == nil {
			factor = p.ParticipationFactor
		}
		result = append(result, portalMeterPoint{
			ID:                  mp.ID,
			Zaehlpunkt:          mp.Zaehlpunkt,
			Anlagenname:         mp.Anlagenname,
			Direction:           mp.Energierichtung,
			Status:              mp.Status,
			ParticipationFactor: factor,
		})
	}
	return result, nil
}

// ChangeMeterPointName handles POST /api/v1/public/portal/meter-point-name
// Body: {"meter_point_id": "<uuid>", "anlagenname": "PV Dach Süd"}
// Lets a member name (or rename) one of their own Zählpunkte; "" removes the name.
// The name is printed next to the Zählpunkt on invoices and in reports.
func (h *MemberPortalHandler) ChangeMeterPointName(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		MeterPointID uuid.UUID `json:"meter_point_id"`
		Anlagenname  string    `json:"anlagenname"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	name := cleanText(req.Anlagenname)
	if utf8.RuneCountInString(name) > maxAnlagennameLen {
		jsonError(w, fmt.Sprintf("Der Name darf höchstens %d Zeichen lang sein", maxAnlagennameLen), http.StatusBadRequest)
		return
	}

	// Only the member's own meter points (same check as ChangeParticipationFactor).
	mps, err := h.meterPointRepo.ListByMember(r.Context(), memberID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	found := false
	for _, mp := range mps {
		if mp.ID == req.MeterPointID {
			found = true
			break
		}
	}
	if !found {
		jsonError(w, "Zählpunkt nicht gefunden", http.StatusNotFound)
		return
	}
	if err := h.meterPointRepo.UpdateAnlagenname(r.Context(), req.MeterPointID, name); err != nil {
		jsonError(w, "Speichern fehlgeschlagen", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]string{"anlagenname": name})
}

// ChangeParticipationFactor handles POST /api/v1/public/portal/change-factor
// Body: {"zaehlpunkt": "...", "participation_factor": 75.0}
// Creates an EC_PRTFACT_CHG EDA process.
func (h *MemberPortalHandler) ChangeParticipationFactor(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// Time-of-day restriction: 09:00–17:00 Vienna time (per EDA protocol).
	viennaLoc, _ := time.LoadLocation("Europe/Vienna")
	now := time.Now().In(viennaLoc)
	if now.Hour() < 9 || now.Hour() >= 17 {
		jsonError(w, "Änderungen des Teilnahmefaktors sind nur zwischen 09:00 und 17:00 Uhr (Wien) möglich", http.StatusUnprocessableEntity)
		return
	}

	var req struct {
		Zaehlpunkt          string  `json:"zaehlpunkt"`
		ParticipationFactor float64 `json:"participation_factor"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Zaehlpunkt == "" {
		jsonError(w, "zaehlpunkt is required", http.StatusBadRequest)
		return
	}
	if req.ParticipationFactor < 1 || req.ParticipationFactor > 100 {
		jsonError(w, "participation_factor muss zwischen 1 und 100 liegen", http.StatusBadRequest)
		return
	}

	// Verify the meter point belongs to this member.
	mps, err := h.meterPointRepo.ListByMember(r.Context(), memberID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	belongs := false
	var matchedMP domain.MeterPoint
	for _, mp := range mps {
		if mp.Zaehlpunkt == req.Zaehlpunkt {
			belongs = true
			matchedMP = mp
			break
		}
	}
	if !belongs {
		jsonError(w, "Zählpunkt nicht gefunden", http.StatusNotFound)
		return
	}

	// A factor change only works for a registered Zählpunkt (otherwise code 189 from the
	// Netzbetreiber).
	if st, err := h.meterPointRepo.GetEDAStatusByMeterPoints(r.Context(), []uuid.UUID{matchedMP.ID}); err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	} else if reason := factorChangeBlockedReason(st[matchedMP.ID].AnmeldungStatus); reason != "" {
		jsonError(w, reason, http.StatusConflict)
		return
	}

	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		jsonError(w, "EEG not found", http.StatusNotFound)
		return
	}
	if eeg.EdaMarktpartnerID == "" || eeg.EdaNetzbetreiberID == "" {
		jsonError(w, "EDA ist für diese Energiegemeinschaft nicht konfiguriert", http.StatusBadRequest)
		return
	}

	// Duplicate check: only one change per Zählpunkt per day.
	dup, err := h.edaProcRepo.HasPendingFactorChangeToday(r.Context(), eegID, req.Zaehlpunkt)
	if err != nil {
		jsonError(w, "failed to check duplicate", http.StatusInternalServerError)
		return
	}
	if dup {
		jsonError(w, "Es gibt bereits eine Teilnahmefaktor-Änderung für diesen Zählpunkt heute", http.StatusConflict)
		return
	}

	// Valid from tomorrow.
	tomorrow := now.AddDate(0, 0, 1)
	validFrom := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 0, 0, 0, 0, time.UTC)

	// Resolve the actual Netzbetreiber-ID from the Zählpunkt — same reasoning as
	// the admin handler (handler/eda.go TeilnahmefaktorAendern): the raw 8-char
	// prefix is not always the correct routing target.
	netzbetreiberTo := eeg.EdaNetzbetreiberID
	if len(req.Zaehlpunkt) >= 8 {
		resolved, ok := netzbetreiber.ResolveRoutingID(req.Zaehlpunkt)
		if !ok {
			jsonError(w, fmt.Sprintf("Unbekannter Netzbetreiber-Code für Zählpunkt %s", req.Zaehlpunkt), http.StatusUnprocessableEntity)
			return
		}
		if !domain.AllowsMultiNetzbetreiber(eeg.GemeinschaftTyp) && resolved != eeg.EdaNetzbetreiberID {
			jsonError(w, fmt.Sprintf("Zählpunkt %s passt nicht zum konfigurierten Netzbetreiber %s", req.Zaehlpunkt, eeg.EdaNetzbetreiberID), http.StatusBadRequest)
			return
		}
		netzbetreiberTo = resolved
	}

	// ECDisModel is declared once for the whole community (eegs.eda_dis_model) —
	// never let a UI path report a Verteilungsmodell that contradicts EEG settings.
	ecDisModel := eeg.EdaDisModel
	if ecDisModel == "" {
		ecDisModel = "D"
	}
	energyDirection := matchedMP.Energierichtung
	if energyDirection == "" {
		energyDirection = "CONSUMPTION"
	}
	shareType := h.eegRepo.ResolveShareType(r.Context(), eeg)

	// DateActivate ("Versorgt seit") must be the Zählpunkt's actual EEG
	// registration date, not the new ValidFrom of this factor change — see the
	// matching fix + comment in handler/eda.go TeilnahmefaktorAendern
	// (ResponseCode 82 "Prozessdatum falsch" otherwise).
	dateActivate := validFrom
	if matchedMP.RegistriertSeit != nil {
		dateActivate = *matchedMP.RegistriertSeit
	}

	convID := uuid.NewString()
	// Teilnahmefaktor-Änderungen werden als ECMPList (ANFORDERUNG_CPF) gesendet,
	// nicht als CPRequest — CPRequest ist nur für CR_REQ_PT/EC_PODLIST gültig.
	// (BuildCPRequest hier war der Bug: edanet kennt für CPRequest+EC_PRTFACT_CHG
	// kein aktiviertes Schema und lehnt mit "No activated XML Schema for
	// MessageType:null Version:null" ab.)
	xmlBody, err := edaxml.BuildECMPList(edaxml.ECMPListParams{
		From:            eeg.EdaMarktpartnerID,
		To:              netzbetreiberTo,
		MessageID:       uuid.NewString(),
		ConversationID:  convID,
		ECID:            eeg.GemeinschaftID,
		ECType:          shareType,
		ECDisModel:      ecDisModel,
		MessageCode:     "ANFORDERUNG_CPF",
		MeteringPoint:   req.Zaehlpunkt,
		DateFrom:        validFrom,
		DateActivate:    dateActivate,
		EnergyDirection: energyDirection,
		ECPartFact:      req.ParticipationFactor,
		// See TODO in handler/eda.go TeilnahmefaktorAendern — same placeholder
		// pending confirmation of the real value from EDA GmbH/Netzbetreiber.
		DataType: "EnergyCommunityRegistration",
	})
	if err != nil {
		jsonError(w, fmt.Sprintf("build XML: %v", err), http.StatusInternalServerError)
		return
	}

	// Scoped to THIS EEG — an unscoped lookup could resolve to a different tenant's
	// active row for the same Zählpunkt string.
	var mpID *uuid.UUID
	if mp, err := h.meterPointRepo.GetLatestByZaehlpunktInEEG(r.Context(), eegID, req.Zaehlpunkt); err == nil {
		id := mp.ID
		mpID = &id
	}

	factor := req.ParticipationFactor
	proc := &domain.EDAProcess{
		EegID:               eegID,
		MeterPointID:        mpID,
		ProcessType:         "EC_PRTFACT_CHG",
		Status:              "pending",
		ConversationID:      convID,
		Zaehlpunkt:          req.Zaehlpunkt,
		ValidFrom:           &validFrom,
		ParticipationFactor: &factor,
		ShareType:           shareType,
		ECDisModel:          ecDisModel,
		EnergyDirection:     energyDirection,
		InitiatedAt:         time.Now().UTC(),
	}
	if err := h.edaProcRepo.Create(r.Context(), proc); err != nil {
		slog.Error("failed to create EDA process for portal factor change", "error", err)
		jsonError(w, "failed to create EDA process", http.StatusInternalServerError)
		return
	}
	if err := h.jobRepo.EnqueueEDA(r.Context(), "EC_PRTFACT_CHG", eeg.EdaMarktpartnerID, netzbetreiberTo,
		eeg.GemeinschaftID, convID, xmlBody, proc.ID, eegID); err != nil {
		slog.Error("failed to enqueue EDA job for portal factor change", "error", err)
		jsonError(w, "failed to queue EDA job", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	jsonOK(w, proc)
}

// ChangeSepaMandate handles POST /api/v1/public/portal/sepa-mandate
// Body: {"iban": "AT...", "confirm": true}
// Archives the member's current SEPA mandate snapshot (old IBAN + prior signature) into
// member_sepa_mandate_history, then stores a freshly signed mandate for the new IBAN —
// the confirming click is the member's own re-consent, captured with IP + timestamp
// just like the onboarding mandate.
func (h *MemberPortalHandler) ChangeSepaMandate(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		IBAN    string `json:"iban"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !req.Confirm {
		jsonError(w, "Bestätigung des SEPA-Mandats ist erforderlich", http.StatusBadRequest)
		return
	}
	if !validIBAN(req.IBAN) {
		jsonError(w, "invalid IBAN (only AT/DE IBANs accepted)", http.StatusBadRequest)
		return
	}
	newIBAN := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(req.IBAN), " ", ""))

	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		jsonError(w, "member not found", http.StatusNotFound)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		jsonError(w, "EEG not found", http.StatusNotFound)
		return
	}

	ip := r.Header.Get("X-Real-IP")
	if ip == "" {
		ip = r.Header.Get("X-Forwarded-For")
	}
	if ip == "" {
		ip = r.RemoteAddr
	}
	signedAt := time.Now().UTC()

	mandateText := eeg.OnboardingContractText
	mandateText = strings.ReplaceAll(mandateText, "{iban}", newIBAN)
	mandateText = strings.ReplaceAll(mandateText, "{datum}", signedAt.Format("02.01.2006"))

	if err := h.memberRepo.SetMandate(r.Context(), member, newIBAN, signedAt, ip, mandateText); err != nil {
		slog.Error("failed to set new SEPA mandate", "error", err, "member_id", memberID)
		jsonError(w, "failed to update mandate", http.StatusInternalServerError)
		return
	}

	go h.sendMandateChangedEmail(eegID, member, member.IBAN, newIBAN)

	jsonOK(w, map[string]string{"iban": newIBAN, "signed_at": signedAt.Format(time.RFC3339)})
}

// SetPassword handles POST /api/v1/public/portal/set-password
// Requires a valid portal session — which can only have been obtained via a prior
// magic-link login — so no separate "current password" check is needed; the session
// itself proves identity. Sets or replaces the member's portal password. Keyed by
// email (not member_id): applies to every EEG membership sharing that email, not just
// the one used to authenticate this request.
func (h *MemberPortalHandler) SetPassword(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if len(req.Password) < 8 {
		jsonError(w, "Das Passwort muss mindestens 8 Zeichen lang sein.", http.StatusBadRequest)
		return
	}

	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		jsonError(w, "member not found", http.StatusNotFound)
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		jsonError(w, "failed to hash password", http.StatusInternalServerError)
		return
	}
	if err := h.portalRepo.SetPassword(r.Context(), member.Email, hash); err != nil {
		jsonError(w, "failed to set password", http.StatusInternalServerError)
		return
	}

	jsonOK(w, map[string]bool{"ok": true})
}

// RequestEmailChange handles POST /api/v1/public/portal/email-change
// Body: {"email": "new@example.com"}
// Sends a verification link to the NEW address; the change is only applied once the
// member clicks that link (ConfirmEmailChange). The old email is not touched or archived
// until then, so a mistyped address can never lock the member out.
func (h *MemberPortalHandler) RequestEmailChange(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil {
		jsonError(w, "Bitte geben Sie eine gültige E-Mail-Adresse ein.", http.StatusBadRequest)
		return
	}
	newEmail := addr.Address

	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		jsonError(w, "member not found", http.StatusNotFound)
		return
	}
	if strings.EqualFold(newEmail, member.Email) {
		jsonError(w, "Das ist bereits Ihre aktuelle E-Mail-Adresse.", http.StatusBadRequest)
		return
	}
	exists, err := h.memberRepo.ExistsByEmailInEEG(r.Context(), eegID, newEmail)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if exists {
		jsonError(w, "Diese E-Mail-Adresse wird bereits verwendet.", http.StatusConflict)
		return
	}

	token, err := h.portalRepo.CreateEmailChangeVerification(r.Context(), memberID, eegID, newEmail)
	if err != nil {
		slog.Error("failed to create email change verification", "error", err, "member_id", memberID)
		jsonError(w, "failed to start email change", http.StatusInternalServerError)
		return
	}

	if eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID); err == nil && eeg != nil && !eeg.IsDemo {
		confirmLink := fmt.Sprintf("%s/portal/email-change/confirm?token=%s", eeg.PortalBaseURL, token)
		go h.sendEmailChangeVerificationLink(eegID, newEmail, member, confirmLink)
	}

	jsonOK(w, map[string]string{"new_email": newEmail})
}

// ConfirmEmailChange handles POST /api/v1/public/portal/email-change/confirm/{token}
// Public — no portal session required, since the member may click the link on a
// different device than the one they requested the change from. Idempotent: confirming
// an already-verified token returns success again instead of erroring.
func (h *MemberPortalHandler) ConfirmEmailChange(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		jsonError(w, "Link ungültig oder abgelaufen.", http.StatusBadRequest)
		return
	}

	v, err := h.portalRepo.FindEmailChangeVerificationByToken(r.Context(), token)
	if err != nil {
		jsonError(w, "Link ungültig oder abgelaufen.", http.StatusBadRequest)
		return
	}
	if time.Now().After(v.ExpiresAt) {
		jsonError(w, "Link ungültig oder abgelaufen.", http.StatusBadRequest)
		return
	}
	if v.VerifiedAt != nil {
		jsonOK(w, map[string]any{"ok": true, "email": v.NewEmail})
		return
	}

	exists, err := h.memberRepo.ExistsByEmailInEEG(r.Context(), v.EegID, v.NewEmail)
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if exists {
		jsonError(w, "Diese E-Mail-Adresse wird bereits verwendet.", http.StatusConflict)
		return
	}

	oldEmail, err := h.portalRepo.ConfirmEmailChange(r.Context(), v)
	if err != nil {
		slog.Error("failed to confirm email change", "error", err, "member_id", v.MemberID)
		jsonError(w, "Link ungültig oder abgelaufen.", http.StatusBadRequest)
		return
	}

	if member, err := h.memberRepo.GetByID(r.Context(), v.MemberID); err == nil && member != nil {
		go h.sendEmailChangedNotifications(v.EegID, member, oldEmail)
	}

	jsonOK(w, map[string]any{"ok": true, "email": v.NewEmail})
}

// sendMandateChangedEmail notifies the member that their SEPA mandate was updated, and
// separately informs the EEG admin (eeg.SMTPFrom) so an IBAN change doesn't go unnoticed —
// same "admin gets a copy" convention used elsewhere for EDA notifications.
func (h *MemberPortalHandler) sendMandateChangedEmail(eegID uuid.UUID, member *domain.Member, oldIBAN, newIBAN string) {
	eeg, err := h.eegRepo.GetByIDInternal(context.Background(), eegID)
	if err != nil || eeg == nil || eeg.SMTPHost == "" || eeg.IsDemo {
		return
	}
	cfg := invoice.SMTPConfigFromEEG(eeg)
	sig := h.mailSignature(eeg.ID)

	fullName := member.FullName()
	if fullName == "" {
		fullName = "Mitglied"
	}

	// --- Notify the member ---
	memberSubject := "Ihr SEPA-Lastschriftmandat wurde aktualisiert"
	memberBody := fmt.Sprintf(`Sehr geehrte/r %s,

Sie haben soeben über Ihr Mitglieder-Portal ein neues SEPA-Lastschriftmandat mit folgender IBAN bestätigt:

%s

Das bisherige Mandat wurde archiviert. Falls Sie diese Änderung nicht selbst vorgenommen haben, kontaktieren Sie uns bitte umgehend.

Mit freundlichen Grüßen
%s`, fullName, newIBAN, sig)

	memberMsg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), member.Email, memberSubject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		memberBody)

	if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "sepa_mandate_changed", member.Email, memberSubject, &member.ID, nil, memberMsg); err != nil {
		slog.Error("sendMandateChangedEmail: failed to send to member", "error", err, "to", member.Email)
	}

	// --- Notify the admin (info only) ---
	if eeg.SMTPFrom == "" || eeg.SMTPFrom == member.Email {
		return
	}
	adminSubject := fmt.Sprintf("IBAN-Änderung: %s hat sein SEPA-Mandat aktualisiert", fullName)
	adminBody := fmt.Sprintf(`Info: Ein Mitglied hat über das Mitglieder-Portal eine neue IBAN bestätigt.

Mitglied: %s (Nr. %s)
Bisherige IBAN: %s
Neue IBAN: %s

Das bisherige Mandat wurde archiviert und ist über die Mandats-Historie auf der Mitgliederseite einsehbar.`,
		fullName, member.MitgliedsNr, orDash(oldIBAN), newIBAN)

	adminMsg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), eeg.SMTPFrom, adminSubject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		adminBody)

	if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "sepa_mandate_changed_admin", eeg.SMTPFrom, adminSubject, &member.ID, nil, adminMsg); err != nil {
		slog.Error("sendMandateChangedEmail: failed to send to admin", "error", err, "to", eeg.SMTPFrom)
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// sendEmailChangeVerificationLink sends the confirmation link to the NEW address only.
// The change is not applied to members.email until this link is clicked.
func (h *MemberPortalHandler) sendEmailChangeVerificationLink(eegID uuid.UUID, newEmail string, member *domain.Member, confirmLink string) {
	eeg, err := h.eegRepo.GetByIDInternal(context.Background(), eegID)
	if err != nil || eeg == nil || eeg.SMTPHost == "" || eeg.IsDemo {
		return
	}
	cfg := invoice.SMTPConfigFromEEG(eeg)
	sig := h.mailSignature(eeg.ID)

	fullName := member.FullName()
	if fullName == "" {
		fullName = "Mitglied"
	}

	subject := "Bitte bestätigen Sie Ihre neue E-Mail-Adresse"
	body := fmt.Sprintf(`Sehr geehrte/r %s,

Sie haben über Ihr Mitglieder-Portal beantragt, Ihre E-Mail-Adresse auf diese Adresse zu ändern.

Bitte bestätigen Sie die Änderung über folgenden Link:

%s

Der Link ist 30 Minuten gültig. Erst nach Bestätigung wird die neue Adresse übernommen.

Falls Sie diese Änderung nicht selbst veranlasst haben, ignorieren Sie diese E-Mail einfach — es wird nichts geändert.

Mit freundlichen Grüßen
%s`, fullName, confirmLink, sig)

	msg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), newEmail, subject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		body)

	if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "portal_email_change_verify", newEmail, subject, &member.ID, nil, msg); err != nil {
		slog.Error("sendEmailChangeVerificationLink: failed to send", "error", err, "to", newEmail)
	}
}

// sendEmailChangedNotifications fires after the new email has been applied: confirms to
// the new address, sends a security notice to the OLD address (in case of account
// takeover), and informs the admin — same "admin gets a copy" convention used for IBAN
// changes.
func (h *MemberPortalHandler) sendEmailChangedNotifications(eegID uuid.UUID, member *domain.Member, oldEmail string) {
	eeg, err := h.eegRepo.GetByIDInternal(context.Background(), eegID)
	if err != nil || eeg == nil || eeg.SMTPHost == "" || eeg.IsDemo {
		return
	}
	cfg := invoice.SMTPConfigFromEEG(eeg)
	sig := h.mailSignature(eeg.ID)

	fullName := member.FullName()
	if fullName == "" {
		fullName = "Mitglied"
	}

	// --- Confirmation to the NEW address ---
	newSubject := "Ihre E-Mail-Adresse wurde geändert"
	newBody := fmt.Sprintf(`Sehr geehrte/r %s,

Ihre E-Mail-Adresse für das Mitglieder-Portal wurde erfolgreich auf diese Adresse geändert.

Mit freundlichen Grüßen
%s`, fullName, sig)
	newMsg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), member.Email, newSubject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		newBody)
	if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "portal_email_change_done", member.Email, newSubject, &member.ID, nil, newMsg); err != nil {
		slog.Error("sendEmailChangedNotifications: failed to send to new address", "error", err, "to", member.Email)
	}

	// --- Security notice to the OLD address ---
	if oldEmail != "" && !strings.EqualFold(oldEmail, member.Email) {
		oldSubject := "Ihre E-Mail-Adresse wurde geändert"
		oldBody := fmt.Sprintf(`Sehr geehrte/r %s,

die für Ihr Mitglieder-Portal hinterlegte E-Mail-Adresse wurde soeben von dieser Adresse auf %s geändert.

Falls Sie diese Änderung nicht selbst vorgenommen haben, kontaktieren Sie uns bitte umgehend, damit wir Ihr Konto absichern können.

Mit freundlichen Grüßen
%s`, fullName, member.Email, sig)
		oldMsg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), oldEmail, oldSubject) +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: text/plain; charset=UTF-8\r\n" +
			"Content-Transfer-Encoding: 8bit\r\n" +
			"\r\n" +
			oldBody)
		if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "portal_email_change_security", oldEmail, oldSubject, &member.ID, nil, oldMsg); err != nil {
			slog.Error("sendEmailChangedNotifications: failed to send to old address", "error", err, "to", oldEmail)
		}
	}

	// --- Admin copy (info only) ---
	if eeg.SMTPFrom == "" || strings.EqualFold(eeg.SMTPFrom, member.Email) {
		return
	}
	adminSubject := fmt.Sprintf("E-Mail-Änderung: %s hat seine E-Mail-Adresse geändert", fullName)
	adminBody := fmt.Sprintf(`Info: Ein Mitglied hat über das Mitglieder-Portal seine E-Mail-Adresse geändert.

Mitglied: %s (Nr. %s)
Bisherige E-Mail: %s
Neue E-Mail: %s`, fullName, member.MitgliedsNr, orDash(oldEmail), member.Email)
	adminMsg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), eeg.SMTPFrom, adminSubject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		adminBody)
	if err := invoice.SendLogged(context.Background(), h.emailLogRepo, cfg, eeg.ID, "portal_email_change_admin", eeg.SMTPFrom, adminSubject, &member.ID, nil, adminMsg); err != nil {
		slog.Error("sendEmailChangedNotifications: failed to send to admin", "error", err, "to", eeg.SMTPFrom)
	}
}
