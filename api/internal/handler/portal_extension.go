package handler

// Portal-Erweiterungen: zusätzliche Tabs im Mitgliederportal, die eine externe
// Seite in einem iframe einbetten. Der Kern kennt nur Titel, Adresse, Freigabe und
// Reihenfolge; was die Seite tut, bleibt Sache des Betreibers.
//
// Die eingebettete Seite fragt das Portal per postMessage nach einem Token. Das
// Portal holt es über POST /api/v1/public/portal/extensions/{id}/token: ein JWT
// (HS256, Schlüssel der Erweiterung) mit iss = Portal-Host, aud = Erweiterungs-ID,
// sub = Mitglieds-ID, eeg_id, member_no, iat, exp (5 min) und jti. Mailadresse und
// Name stehen nicht darin; das Token steht nie in einer URL.
//
// Ohne Eintrag in portal_extensions zeigt das Portal nichts (Standard: keine).

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	maxPortalExtensionTitleLen    = 40
	maxPortalExtensionURLLen      = 500
	maxPortalExtensionMembers     = 1000
	maxPortalExtensionMemberNoLen = 32
	portalExtensionTokenTTL       = 5 * time.Minute
)

// normalizePortalExtensionTitle trims the title; 1–40 characters, no control characters.
func normalizePortalExtensionTitle(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n == 0 || n > maxPortalExtensionTitleLen {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// normalizePortalExtensionURL accepts an absolute https URL with a host and without
// user info, at most 500 characters.
func normalizePortalExtensionURL(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxPortalExtensionURLLen || strings.ContainsAny(s, " \t\r\n\"<>") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" || u.User != nil {
		return "", false
	}
	return s, true
}

// portalExtensionOrigin returns scheme://host[:port] of an extension URL ("" if invalid).
func portalExtensionOrigin(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// normalizePortalExtensionMembers cleans the release list. nil means "all members".
// A given list is trimmed, deduplicated and must keep at least one entry.
func normalizePortalExtensionMembers(in []string) ([]string, bool) {
	if in == nil {
		return nil, true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		if utf8.RuneCountInString(v) > maxPortalExtensionMemberNoLen {
			return nil, false
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 || len(out) > maxPortalExtensionMembers {
		return nil, false
	}
	return out, true
}

// canonicalMemberNo makes member numbers comparable: trimmed, upper case, and a purely
// numeric value without leading zeros ("001" and "0001" both become "1").
func canonicalMemberNo(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return s
		}
	}
	if t := strings.TrimLeft(s, "0"); t != "" {
		return t
	}
	return "0"
}

// portalExtensionVisible reports whether a member with this member number and status sees
// the tab. Members who left (INACTIVE) see no extensions; like the portal login itself,
// members still being registered (NEW, REGISTERED) do.
func portalExtensionVisible(e repository.PortalExtension, memberNo, memberStatus string) bool {
	if !e.Enabled || memberStatus == "INACTIVE" {
		return false
	}
	if e.MemberNumbers == nil {
		return true
	}
	memberNo = canonicalMemberNo(memberNo)
	if memberNo == "" {
		return false
	}
	for _, n := range e.MemberNumbers {
		if canonicalMemberNo(n) == memberNo {
			return true
		}
	}
	return false
}

// unknownPortalExtensionMembers returns the released member numbers that match no member
// of the EEG (compared like portalExtensionVisible), in the given order.
func unknownPortalExtensionMembers(released, existing []string) []string {
	known := map[string]bool{}
	for _, n := range existing {
		if c := canonicalMemberNo(n); c != "" {
			known[c] = true
		}
	}
	out := []string{}
	for _, n := range released {
		if !known[canonicalMemberNo(n)] {
			out = append(out, n)
		}
	}
	return out
}

// samePortalHost reports whether an extension URL points to the portal's own host. Such a
// page would run with the portal's origin and, with allow-scripts plus allow-same-origin,
// could lift the iframe sandbox; it is therefore rejected.
func samePortalHost(extensionURL, portalBaseURL string) bool {
	host := portalHost(portalBaseURL)
	if host == "" {
		return false
	}
	u, err := url.Parse(extensionURL)
	if err != nil {
		return false
	}
	ph, err := url.Parse("https://" + host)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), ph.Hostname())
}

// newPortalExtensionSecret returns 32 random bytes, base64url without padding.
func newPortalExtensionSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// portalExtensionClaims is the payload of the member token for an extension.
type portalExtensionClaims struct {
	EegID    string `json:"eeg_id"`
	MemberNo string `json:"member_no"`
	jwt.RegisteredClaims
}

// signPortalExtensionToken builds the member token for an extension.
func signPortalExtensionToken(secret, issuer string, extensionID, memberID, eegID uuid.UUID, memberNo string, now time.Time) (string, error) {
	if secret == "" {
		return "", errors.New("empty extension secret")
	}
	jti := make([]byte, 16)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	claims := portalExtensionClaims{
		EegID:    eegID.String(),
		MemberNo: memberNo,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Audience:  jwt.ClaimStrings{extensionID.String()},
			Subject:   memberID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(portalExtensionTokenTTL)),
			ID:        base64.RawURLEncoding.EncodeToString(jti),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// portalHost returns the host of an organization's portal_base_url; "" if it is unset or
// not an absolute http(s) URL.
func portalHost(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return strings.ToLower(u.Host)
}

// portalExtensionBody is the create/update body. On update an omitted field stays
// unchanged; member_numbers: omitted = unchanged, null = all members, list = these members.
type portalExtensionBody struct {
	Title         *string         `json:"title"`
	URL           *string         `json:"url"`
	MemberNumbers json.RawMessage `json:"member_numbers"`
	SortOrder     *int            `json:"sort_order"`
	Enabled       *bool           `json:"enabled"`
}

// decodePortalExtensionBody validates a create body (current == nil: title and url
// required, enabled defaults to true, sort_order to 0, member_numbers to all) or applies an
// update body to a copy of the current extension.
func decodePortalExtensionBody(r *http.Request, current *repository.PortalExtension) (repository.PortalExtension, string) {
	var b portalExtensionBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		return repository.PortalExtension{}, "invalid request body"
	}
	ext := repository.PortalExtension{Enabled: true}
	if current != nil {
		ext = *current
	} else if b.Title == nil || b.URL == nil {
		return repository.PortalExtension{}, "title and url are required"
	}
	if b.Title != nil {
		title, ok := normalizePortalExtensionTitle(*b.Title)
		if !ok {
			return repository.PortalExtension{}, "title must have 1 to 40 characters"
		}
		ext.Title = title
	}
	if b.URL != nil {
		u, ok := normalizePortalExtensionURL(*b.URL)
		if !ok {
			return repository.PortalExtension{}, "url must be an https:// URL (max. 500 characters)"
		}
		ext.URL = u
	}
	if b.MemberNumbers != nil {
		var list []string
		if err := json.Unmarshal(b.MemberNumbers, &list); err != nil {
			return repository.PortalExtension{}, "member_numbers must be null (all members) or a list of member numbers"
		}
		members, ok := normalizePortalExtensionMembers(list)
		if !ok {
			return repository.PortalExtension{}, "member_numbers must be null (all members) or a list of 1 to 1000 member numbers"
		}
		ext.MemberNumbers = members
	}
	if b.SortOrder != nil {
		if *b.SortOrder < 0 || *b.SortOrder > 1000 {
			return repository.PortalExtension{}, "sort_order must be between 0 and 1000"
		}
		ext.SortOrder = *b.SortOrder
	}
	if b.Enabled != nil {
		ext.Enabled = *b.Enabled
	}
	return ext, ""
}

// portalExtensionSaved is the response of create and update: the extension, the signing key
// when a new one was created (create, or update with a changed origin), and the released
// member numbers that match no member of the EEG.
type portalExtensionSaved struct {
	Extension      *repository.PortalExtension `json:"extension"`
	Secret         string                      `json:"secret,omitempty"`
	UnknownMembers []string                    `json:"unknown_member_numbers"`
}

func portalExtensionIDParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "extensionID"))
	if err != nil {
		jsonError(w, "invalid extension ID", http.StatusBadRequest)
		return uuid.Nil, false
	}
	return id, true
}

// ListPortalExtensions handles GET /api/v1/eegs/{eegID}/portal-extensions — without secrets.
func (h *EEGHandler) ListPortalExtensions(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	list, err := h.eegRepo.ListPortalExtensions(r.Context(), eeg.ID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, list)
}

// CreatePortalExtension handles POST /api/v1/eegs/{eegID}/portal-extensions (admins).
// The response carries the signing key once: {"extension": …, "secret": "…"}.
func (h *EEGHandler) CreatePortalExtension(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	ext, msg := decodePortalExtensionBody(r, nil)
	if msg != "" {
		jsonError(w, msg, http.StatusBadRequest)
		return
	}
	if portalHost(eeg.PortalBaseURL) == "" {
		jsonError(w, "portal_base_url of the organization is not configured", http.StatusBadRequest)
		return
	}
	if samePortalHost(ext.URL, eeg.PortalBaseURL) {
		jsonError(w, "url must not point to the member portal's own host", http.StatusBadRequest)
		return
	}
	ext.EegID = eeg.ID
	secret, err := newPortalExtensionSecret()
	if err != nil {
		jsonError(w, "failed to create key", http.StatusInternalServerError)
		return
	}
	created, err := h.eegRepo.CreatePortalExtension(r.Context(), ext, secret)
	if err != nil {
		slog.Error("portal extension: create failed", "error", err, "eeg_id", eeg.ID)
		jsonError(w, "failed to save extension", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(portalExtensionSaved{
		Extension: created, Secret: secret, UnknownMembers: h.unknownMembers(r, eeg.ID, created.MemberNumbers),
	})
}

// unknownMembers lists released member numbers without a matching member ([] on error).
func (h *EEGHandler) unknownMembers(r *http.Request, eegID uuid.UUID, released []string) []string {
	if released == nil {
		return []string{}
	}
	existing, err := h.eegRepo.ListMemberNumbers(r.Context(), eegID)
	if err != nil {
		slog.Warn("portal extension: member numbers not checked", "error", err, "eeg_id", eegID)
		return []string{}
	}
	return unknownPortalExtensionMembers(released, existing)
}

// UpdatePortalExtension handles PUT /api/v1/eegs/{eegID}/portal-extensions/{extensionID} (admins).
func (h *EEGHandler) UpdatePortalExtension(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	id, ok := portalExtensionIDParam(w, r)
	if !ok {
		return
	}
	current, err := h.eegRepo.GetPortalExtension(r.Context(), eeg.ID, id)
	if errors.Is(err, repository.ErrPortalExtensionNotFound) {
		jsonError(w, "extension not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("portal extension: load failed", "error", err, "extension_id", id)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	ext, msg := decodePortalExtensionBody(r, current)
	if msg != "" {
		jsonError(w, msg, http.StatusBadRequest)
		return
	}
	// Only a changed URL is checked: renaming or toggling must not fail because the portal
	// host was configured after the extension was saved.
	if ext.URL != current.URL && samePortalHost(ext.URL, eeg.PortalBaseURL) {
		jsonError(w, "url must not point to the member portal's own host", http.StatusBadRequest)
		return
	}
	// A new target origin gets a new key, so the previous page cannot verify tokens any more.
	// The repository decides against the stored URL while the row is locked.
	updated, secret, err := h.eegRepo.UpdatePortalExtension(r.Context(), ext, func(oldURL string) (string, error) {
		if portalExtensionOrigin(ext.URL) == portalExtensionOrigin(oldURL) {
			return "", nil
		}
		return newPortalExtensionSecret()
	})
	if errors.Is(err, repository.ErrPortalExtensionNotFound) {
		jsonError(w, "extension not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("portal extension: update failed", "error", err, "extension_id", id)
		jsonError(w, "failed to save extension", http.StatusInternalServerError)
		return
	}
	if secret != "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	jsonOK(w, portalExtensionSaved{
		Extension: updated, Secret: secret, UnknownMembers: h.unknownMembers(r, eeg.ID, updated.MemberNumbers),
	})
}

// RotatePortalExtensionSecret handles POST …/portal-extensions/{extensionID}/rotate-secret
// (admins) → {"secret": "…"}, shown once. Tokens signed with the old key stop verifying.
func (h *EEGHandler) RotatePortalExtensionSecret(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	id, ok := portalExtensionIDParam(w, r)
	if !ok {
		return
	}
	secret, err := newPortalExtensionSecret()
	if err != nil {
		jsonError(w, "failed to create key", http.StatusInternalServerError)
		return
	}
	err = h.eegRepo.SetPortalExtensionSecret(r.Context(), eeg.ID, id, secret)
	if errors.Is(err, repository.ErrPortalExtensionNotFound) {
		jsonError(w, "extension not found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "failed to save key", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]string{"secret": secret})
}

// DeletePortalExtension handles DELETE …/portal-extensions/{extensionID} (admins).
func (h *EEGHandler) DeletePortalExtension(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	id, ok := portalExtensionIDParam(w, r)
	if !ok {
		return
	}
	err := h.eegRepo.DeletePortalExtension(r.Context(), eeg.ID, id)
	if errors.Is(err, repository.ErrPortalExtensionNotFound) {
		jsonError(w, "extension not found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "failed to delete extension", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type portalExtensionTab struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	URL   string    `json:"url"`
}

// GetPortalExtensions handles GET /api/v1/public/portal/extensions → the tabs this
// member may see, [] if none.
func (h *MemberPortalHandler) GetPortalExtensions(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if errors.Is(err, pgx.ErrNoRows) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("portal extensions: member lookup failed", "error", err, "member_id", memberID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	list, err := h.eegRepo.ListPortalExtensions(r.Context(), eegID)
	if err != nil {
		slog.Error("portal extensions: list failed", "error", err, "eeg_id", eegID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	out := []portalExtensionTab{}
	for _, e := range list {
		if portalExtensionVisible(e, member.MitgliedsNr, member.Status) {
			out = append(out, portalExtensionTab{ID: e.ID, Title: e.Title, URL: e.URL})
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, out)
}

// portalKeyLimiter limits requests per key (here: per member).
type portalKeyLimiter interface{ Allow(key string) bool }

// SetPortalExtensionTokenLimit sets the per-member limit for extension tokens.
func (h *MemberPortalHandler) SetPortalExtensionTokenLimit(l portalKeyLimiter) {
	h.extensionTokenLimit = l
}

// PostPortalExtensionToken handles POST /api/v1/public/portal/extensions/{extensionID}/token
// → {"token": "…", "expires_in": 300}; 404 if the member may not see the tab, 429 above
// the per-member limit, 503 if the key or the portal address is missing.
func (h *MemberPortalHandler) PostPortalExtensionToken(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id, ok := portalExtensionIDParam(w, r)
	if !ok {
		return
	}
	if h.extensionTokenLimit != nil && !h.extensionTokenLimit.Allow(memberID.String()) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if errors.Is(err, pgx.ErrNoRows) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("portal extension token: member lookup failed", "error", err, "member_id", memberID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	ext, err := h.eegRepo.GetPortalExtension(r.Context(), eegID, id)
	if errors.Is(err, repository.ErrPortalExtensionNotFound) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("portal extension token: extension lookup failed", "error", err, "extension_id", id)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	if !portalExtensionVisible(*ext, member.MitgliedsNr, member.Status) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	secret, err := h.eegRepo.PortalExtensionSecret(r.Context(), eegID, id)
	if err != nil || secret == "" {
		slog.Error("portal extension token: key unavailable", "error", err, "extension_id", id)
		jsonError(w, "extension key unavailable", http.StatusServiceUnavailable)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		slog.Error("portal extension token: EEG lookup failed", "error", err, "eeg_id", eegID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	issuer := portalHost(eeg.PortalBaseURL)
	if issuer == "" {
		slog.Error("portal extension token: portal_base_url missing or without scheme", "eeg_id", eegID)
		jsonError(w, "portal address not configured", http.StatusServiceUnavailable)
		return
	}
	token, err := signPortalExtensionToken(secret, issuer, id, memberID, eegID, member.MitgliedsNr, time.Now())
	if err != nil {
		jsonError(w, "failed to sign token", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]any{"token": token, "expires_in": int(portalExtensionTokenTTL.Seconds())})
}
