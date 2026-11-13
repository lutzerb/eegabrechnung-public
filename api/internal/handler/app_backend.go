package handler

// App-Schnittstelle Stufe 1, Zugang für App-Backends.
//
// Ein App-Backend (z. B. der Dienst, der die Geräte-Sessions einer Mitglieder-App
// hält) meldet sich mit einem API-Schlüssel an (Authorization: Bearer <key>) und
// erreicht nur Mitglieder seiner Organisation. Verwaltet werden die Backends von
// Admins unter /api/v1/app-backends. Alles nur mit APP_INTERFACE_ENABLED=true.
//
// Anmeldung (dieser PR):
//   POST /api/v1/app-backend/login-tokens/resolve  {token} oder {code}
//   POST /api/v1/app-backend/login/email           {email}            → immer 202
//   POST /api/v1/app-backend/login/password        {email, password}  → {token, expires_in}

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	appBackendKeyPrefix   = "eab_"
	appEmailTokenTTL      = 10 * time.Minute
	appPasswordTokenTTL   = 2 * time.Minute
	maxAppBackendNameLen  = 60
	maxAppBackendTokenLen = 512
)

type ctxKeyAppBackend struct{}

// appKeyLimiter limits by an arbitrary key (mail address, backend).
type appKeyLimiter interface{ Allow(key string) bool }

// appFailureLimiter counts only failures: every attempt is reserved with Allow before the
// password is checked (so parallel requests cannot all pass a check-then-count gap) and
// given back with Refund when the attempt succeeds.
type appFailureLimiter interface {
	appKeyLimiter
	Refund(key string)
}

// AppBackendLimits are the per-key limits of the app-backend endpoints. The backend
// calls from its own server, so per-IP limits would hit all its users at once; the
// limits per app client IP belong in the backend. Mail and password limits are kept per
// backend and address, so the holder of one backend key cannot lock members out for
// another backend; the password limit counts failed attempts only.
type AppBackendLimits struct {
	EmailPerAddress    appKeyLimiter     // 10 je Stunde, Backend und Adresse
	PasswordPerAddress appFailureLimiter // 5 Fehlversuche je 15 min, Backend und Adresse
	CodePerBackend     appKeyLimiter     // 100 je Stunde
	DataPerBackend     appKeyLimiter     // Datenabfragen je Mitglied: 300 je Minute und Backend
}

func appLimitKey(b *repository.AppBackend, email string) string { return b.ID.String() + "|" + email }

// SetAppBackends gives the portal handler the app-backend repository and limits and
// starts the bounded sender for login-link mails.
func (h *MemberPortalHandler) SetAppBackends(repo *repository.AppBackendRepository, limits AppBackendLimits) {
	h.appBackends = repo
	h.appBackendLimits = limits
	if h.appLoginMails == nil {
		h.appLoginMails = make(chan appLoginMail, appLoginMailQueue)
		for i := 0; i < appLoginMailWorkers; i++ {
			go func() {
				for m := range h.appLoginMails {
					h.sendAppLoginEmail(m)
				}
			}()
		}
	}
}

// Login-link mails go through a small fixed pool instead of one goroutine per request:
// at most appLoginMailQueue waiting, appLoginMailWorkers sending. A full queue or a failed
// send removes the token again, so no valid token without a mail remains.
const (
	appLoginMailQueue   = 100
	appLoginMailWorkers = 2
	appLoginMailTimeout = 30 * time.Second
)

type appLoginMail struct {
	eeg       *domain.EEG
	to, name  string
	link      string
	tokenHash string
}

func newAppBackendKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return appBackendKeyPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// normalizePairingCode: upper case, without separators, O→0, I and L→1; "" if the
// result is not 8 Crockford-Base32 characters.
func normalizePairingCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case ' ', '-', '_', '.':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len(out) != 8 {
		return ""
	}
	for _, r := range out {
		if !strings.ContainsRune(crockfordAlphabet, r) {
			return ""
		}
	}
	return out
}

func normalizeAppBackendName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	return s, n > 0 && n <= maxAppBackendNameLen
}

// AppBackendAuth authenticates an app backend by its API key and stores it in the context.
func (h *MemberPortalHandler) AppBackendAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		key = strings.TrimSpace(key)
		if !ok || !strings.HasPrefix(key, appBackendKeyPrefix) || len(key) > 200 || h.appBackends == nil {
			jsonError(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		b, err := h.appBackends.FindActiveByKeyHash(r.Context(), sha256Hex(key))
		if err != nil {
			jsonError(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyAppBackend{}, b)))
	})
}

func appBackendFromContext(ctx context.Context) *repository.AppBackend {
	b, _ := ctx.Value(ctxKeyAppBackend{}).(*repository.AppBackend)
	return b
}

// appBackendAvailable reports whether the app interface is on and the EEG's
// organization has an active backend (condition for the "App verbinden" tab).
func (h *MemberPortalHandler) appBackendAvailable(ctx context.Context, eeg *domain.EEG) bool {
	if !h.appConnect.Enabled || h.appBackends == nil || eeg == nil {
		return false
	}
	ok, err := h.appBackends.HasActive(ctx, eeg.OrganizationID)
	if err != nil {
		slog.Error("app backend: availability check failed", "error", err, "organization_id", eeg.OrganizationID)
	}
	return err == nil && ok
}

// ResolveAppLoginToken handles POST /api/v1/app-backend/login-tokens/resolve.
// Body {token} (tok from the QR JWT, whose signature the backend checks, or a raw token
// from mail/password) or {code}. → {member_ref, eeg_id, source, expires_at}. A token can
// be resolved once (consumed_at is set in the same statement), only for a member of the
// backend's organization who has not left. Everything else is 404 — unknown, expired,
// already used, member left, or another organization (the last one with a log entry).
func (h *MemberPortalHandler) ResolveAppLoginToken(w http.ResponseWriter, r *http.Request) {
	b := appBackendFromContext(r.Context())
	var req struct {
		Token string `json:"token"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Token == "") == (req.Code == "") {
		jsonError(w, `expected {"token": "…"} or {"code": "…"}`, http.StatusBadRequest)
		return
	}
	var (
		hash   string
		byCode bool
	)
	if req.Code != "" {
		if h.appBackendLimits.CodePerBackend != nil && !h.appBackendLimits.CodePerBackend.Allow(b.ID.String()) {
			jsonError(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		code := normalizePairingCode(req.Code)
		if code == "" {
			jsonError(w, "not found", http.StatusNotFound)
			return
		}
		hash, byCode = sha256Hex(code), true
	} else {
		tok := strings.TrimSpace(req.Token)
		if len(tok) < 32 || len(tok) > 128 {
			jsonError(w, "not found", http.StatusNotFound)
			return
		}
		hash = sha256Hex(tok)
	}
	m, err := h.portalRepo.ConsumeAppLoginToken(r.Context(), hash, byCode, b.OrganizationID)
	if errors.Is(err, pgx.ErrNoRows) {
		if other, err := h.portalRepo.FindValidAppLoginToken(r.Context(), hash, byCode); err == nil && other.OrganizationID != b.OrganizationID {
			slog.Warn("app backend: login token of another organization", "app_backend_id", b.ID, "member_ref", other.MemberID)
		}
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("app backend: resolving login token failed", "error", err, "app_backend_id", b.ID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{
		"member_ref": m.MemberID.String(),
		"eeg_id":     m.EegID.String(),
		"source":     m.Source,
		"expires_at": m.ExpiresAt.Format(time.RFC3339),
	})
}

// AppLoginEmail handles POST /api/v1/app-backend/login/email {email}: always 202. If the
// address belongs to an active member of the backend's organization, a login token
// (source email, 10 min) is created and https://<portal-host>/app/pair?t=<token> is sent
// via the EEG's SMTP settings — for several memberships, as in the portal, the
// alphabetically first EEG.
func (h *MemberPortalHandler) AppLoginEmail(w http.ResponseWriter, r *http.Request) {
	b := appBackendFromContext(r.Context())
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	accepted := func() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"ok":true}`))
	}
	if email == "" || len(email) > 254 || !strings.Contains(email, "@") {
		accepted()
		return
	}
	if h.appBackendLimits.EmailPerAddress != nil && !h.appBackendLimits.EmailPerAddress.Allow(appLimitKey(b, email)) {
		accepted() // dieselbe Antwort: keine Rückschlüsse auf die Adresse
		return
	}
	choices, err := h.portalRepo.FindMembersByEmail(r.Context(), email, b.OrganizationID)
	if err != nil {
		slog.Error("app login email: member lookup failed", "error", err)
	}
	if err != nil || len(choices) == 0 {
		accepted()
		return
	}
	c := choices[0]
	if c.IsDemo {
		accepted()
		return
	}
	// Ohne Mailversand kein Token: SMTP und Portal-Adresse müssen vorher feststehen.
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), c.EegID)
	if err != nil || eeg.SMTPHost == "" {
		slog.Error("app login email: EEG SMTP not configured, no token created", "eeg_id", c.EegID, "error", err)
		accepted()
		return
	}
	token, err := newAppLoginToken()
	if err != nil {
		accepted()
		return
	}
	link := appPairLink(c.PortalBaseURL, token)
	if link == "" {
		slog.Error("app login email: portal_base_url not configured, no token created", "eeg_id", c.EegID)
		accepted()
		return
	}
	tokenHash := sha256Hex(token)
	if err := h.portalRepo.CreateAppLoginToken(r.Context(), tokenHash, "", c.MemberID, "email", appEmailTokenTTL); err != nil {
		slog.Error("app login email: failed to store token", "error", err)
		accepted()
		return
	}
	mail := appLoginMail{eeg: eeg, to: c.Email, name: strings.TrimSpace(c.Name1 + " " + c.Name2), link: link, tokenHash: tokenHash}
	select {
	case h.appLoginMails <- mail:
	default:
		slog.Error("app login email: send queue full, token removed", "eeg_id", c.EegID)
		h.dropAppLoginToken(tokenHash)
	}
	accepted()
}

// dropAppLoginToken removes a token whose mail could not be sent.
func (h *MemberPortalHandler) dropAppLoginToken(tokenHash string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.portalRepo.DeleteAppLoginToken(ctx, tokenHash); err != nil {
		slog.Error("app login email: failed to remove token", "error", err)
	}
}

func (h *MemberPortalHandler) sendAppLoginEmail(m appLoginMail) {
	ctx, cancel := context.WithTimeout(context.Background(), appLoginMailTimeout)
	defer cancel()
	eeg, toEmail, name, link := m.eeg, m.to, m.name, m.link
	if name == "" {
		name = "Mitglied"
	}
	subject := "Ihr Anmeldelink für die App"
	body := fmt.Sprintf(`Sehr geehrte/r %s,

Sie haben die Anmeldung in der App mit Ihrer E-Mail-Adresse angefordert.

Öffnen Sie diesen Link auf dem Gerät, auf dem die App installiert ist:

%s

Der Link ist 10 Minuten gültig und kann nur für eine Anmeldung verwendet werden.

Falls Sie keine Anmeldung angefordert haben, können Sie diese E-Mail ignorieren.

Mit freundlichen Grüßen
%s`, name, link, h.mailSignature(eeg.ID))

	msg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), toEmail, subject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		body)
	cfg := invoice.SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}
	if err := invoice.SendLogged(ctx, h.emailLogRepo, cfg, eeg.ID, "app_login_link", toEmail, subject, nil, nil, msg); err != nil {
		slog.Error("app login email: failed to send, token removed", "error", err, "eeg_id", eeg.ID)
		h.dropAppLoginToken(m.tokenHash)
	}
}

// AppLoginPassword handles POST /api/v1/app-backend/login/password {email, password}:
// checks the member's portal password → {token, expires_in} (source password, 2 min);
// every failure gives the same 401.
func (h *MemberPortalHandler) AppLoginPassword(w http.ResponseWriter, r *http.Request) {
	b := appBackendFromContext(r.Context())
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	invalid := func() { jsonError(w, "invalid credentials", http.StatusUnauthorized) }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		invalid()
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" || len(req.Password) > 1000 {
		invalid()
		return
	}
	limitKey := appLimitKey(b, email)
	limit := h.appBackendLimits.PasswordPerAddress
	// Der Versuch wird vor der Prüfung reserviert und bei Erfolg zurückgegeben, sonst ließen
	// sich mit gleichzeitigen Anfragen mehr als 5 Passwörter je Fenster probieren.
	if limit != nil && !limit.Allow(limitKey) {
		jsonError(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	failed := func() { invalid() }
	// Ohne gespeichertes Passwort wird gegen einen Platzhalter geprüft, damit die Laufzeit
	// nicht verrät, ob die Adresse ein Portal-Passwort hat.
	hash, err := h.portalRepo.FindPasswordHash(r.Context(), email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Error("app login password: lookup failed", "error", err)
	}
	if err != nil || hash == "" {
		auth.CheckPassword(dummyPasswordHash(), req.Password)
		failed()
		return
	}
	if !auth.CheckPassword(hash, req.Password) {
		failed()
		return
	}
	choices, err := h.portalRepo.FindMembersByEmail(r.Context(), email, b.OrganizationID)
	if err != nil || len(choices) == 0 {
		failed()
		return
	}
	if limit != nil {
		limit.Refund(limitKey) // erfolgreiche Anmeldungen zählen nicht
	}
	token, err := newAppLoginToken()
	if err != nil {
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := h.portalRepo.CreateAppLoginToken(r.Context(), sha256Hex(token), "", choices[0].MemberID, "password", appPasswordTokenTTL); err != nil {
		slog.Error("app login password: failed to store token", "error", err)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]any{"token": token, "expires_in": int(appPasswordTokenTTL.Seconds())})
}

var (
	dummyPasswordOnce sync.Once
	dummyPassword     string
)

// dummyPasswordHash is a bcrypt hash with the cost of real portal passwords, compared
// against when an address has none.
func dummyPasswordHash() string {
	dummyPasswordOnce.Do(func() {
		dummyPassword, _ = auth.HashPassword("no-portal-password-" + uuid.NewString())
	})
	return dummyPassword
}

// AppBackendAdminHandler manages app backends of the admin's organization. The routes
// sit behind auth.RequireAdmin.
type AppBackendAdminHandler struct {
	repo   *repository.AppBackendRepository
	policy AppCallbackPolicy
}

func NewAppBackendAdminHandler(repo *repository.AppBackendRepository, policy AppCallbackPolicy) *AppBackendAdminHandler {
	return &AppBackendAdminHandler{repo: repo, policy: policy}
}

func appBackendOrg(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	claims := auth.ClaimsFromContext(r.Context())
	if claims == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return uuid.Nil, false
	}
	return claims.OrganizationID, true
}

type appBackendBody struct {
	Name            *string `json:"name"`
	CallbackBaseURL *string `json:"callback_base_url"`
	CallbackToken   *string `json:"callback_token"`
}

func decodeAppBackendBody(r *http.Request, policy AppCallbackPolicy) (name string, callbackURL *string, token *string, msg string) {
	var b appBackendBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == nil {
		return "", nil, nil, "name is required"
	}
	n, ok := normalizeAppBackendName(*b.Name)
	if !ok {
		return "", nil, nil, "name must have 1 to 60 characters"
	}
	var cb *string
	if b.CallbackBaseURL != nil {
		checked, err := policy.CheckURL(*b.CallbackBaseURL)
		if err != nil {
			return "", nil, nil, err.Error()
		}
		cb = &checked
	}
	if b.CallbackToken != nil {
		t := strings.TrimSpace(*b.CallbackToken)
		if len(t) > maxAppBackendTokenLen {
			return "", nil, nil, "callback_token is too long"
		}
		token = &t
	}
	return n, cb, token, ""
}

// List handles GET /api/v1/app-backends.
func (h *AppBackendAdminHandler) List(w http.ResponseWriter, r *http.Request) {
	org, ok := appBackendOrg(w, r)
	if !ok {
		return
	}
	list, err := h.repo.List(r.Context(), org)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, list)
}

// Create handles POST /api/v1/app-backends {name, callback_base_url, callback_token}
// → 201 {backend, api_key}; the API key is shown only here.
func (h *AppBackendAdminHandler) Create(w http.ResponseWriter, r *http.Request) {
	org, ok := appBackendOrg(w, r)
	if !ok {
		return
	}
	name, cb, token, msg := decodeAppBackendBody(r, h.policy)
	if msg != "" {
		jsonError(w, msg, http.StatusBadRequest)
		return
	}
	key, err := newAppBackendKey()
	if err != nil {
		jsonError(w, "failed to create key", http.StatusInternalServerError)
		return
	}
	t, cbURL := "", ""
	if token != nil {
		t = *token
	}
	if cb != nil {
		cbURL = *cb
	}
	b, err := h.repo.Create(r.Context(), org, name, sha256Hex(key), cbURL, t)
	if err != nil {
		jsonError(w, "failed to save app backend", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]any{"backend": b, "api_key": key})
}

func appBackendIDParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "backendID"))
	if err != nil {
		jsonError(w, "invalid app backend ID", http.StatusBadRequest)
		return uuid.Nil, false
	}
	return id, true
}

// Update handles PUT /api/v1/app-backends/{backendID}; without callback_base_url or
// callback_token the stored one stays, "" removes it.
func (h *AppBackendAdminHandler) Update(w http.ResponseWriter, r *http.Request) {
	org, ok := appBackendOrg(w, r)
	if !ok {
		return
	}
	id, ok := appBackendIDParam(w, r)
	if !ok {
		return
	}
	name, cb, token, msg := decodeAppBackendBody(r, h.policy)
	if msg != "" {
		jsonError(w, msg, http.StatusBadRequest)
		return
	}
	b, err := h.repo.Update(r.Context(), org, id, name, cb, token)
	if errors.Is(err, repository.ErrAppBackendNotFound) {
		jsonError(w, "app backend not found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "failed to save app backend", http.StatusInternalServerError)
		return
	}
	jsonOK(w, b)
}

// RotateKey handles POST /api/v1/app-backends/{backendID}/rotate-key → {api_key}.
func (h *AppBackendAdminHandler) RotateKey(w http.ResponseWriter, r *http.Request) {
	org, ok := appBackendOrg(w, r)
	if !ok {
		return
	}
	id, ok := appBackendIDParam(w, r)
	if !ok {
		return
	}
	key, err := newAppBackendKey()
	if err != nil {
		jsonError(w, "failed to create key", http.StatusInternalServerError)
		return
	}
	err = h.repo.SetKeyHash(r.Context(), org, id, sha256Hex(key))
	if errors.Is(err, repository.ErrAppBackendNotFound) {
		jsonError(w, "app backend not found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "failed to save key", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]string{"api_key": key})
}

// Revoke handles POST /api/v1/app-backends/{backendID}/revoke → 204; the key stops working at once.
func (h *AppBackendAdminHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	org, ok := appBackendOrg(w, r)
	if !ok {
		return
	}
	id, ok := appBackendIDParam(w, r)
	if !ok {
		return
	}
	err := h.repo.Revoke(r.Context(), org, id)
	if errors.Is(err, repository.ErrAppBackendNotFound) {
		jsonError(w, "app backend not found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "failed to revoke app backend", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
