package handler

// App-Schnittstelle Stufe 1, Rückrufe: Verbindungswünsche und Geräte-Sessions liegen
// beim App-Backend. Das Portal fragt sie dort ab — mit dem Vertrag, den die
// GrünLicht-API heute schon anbietet (Felder in camelCase, IDs als Zahl oder Text):
//
//   GET    {callback}/internal/pairings?member_ref=   → [{id, pairingCode, deviceLabel, requestedAt}]
//   POST   {callback}/internal/pairings/{id}/confirm  → 204, 404 unbekannt, 410 abgelaufen
//   POST   {callback}/internal/pairings/{id}/reject   → 204
//   GET    {callback}/internal/sessions?member_ref=   → [{id, deviceLabel, createdAt, lastUsedAt}]
//   DELETE {callback}/internal/sessions/{id}          → 204
//
// Der Kern sendet den Rückruf-Schlüssel als Authorization: Bearer und, für die
// heutige GrünLicht-API, zusätzlich als X-Service-Token. member_ref kommt immer aus
// der Portal-Session und geht auch bei Bestätigen, Ablehnen und Trennen als
// ?member_ref= mit, damit das Backend die Zuordnung selbst atomar prüfen kann; der Kern
// prüft vorher zusätzlich, dass die ID in der Liste dieses Mitglieds steht. Nach dem
// Bestätigen bzw. Trennen geht eine Mail an die Adresse des Mitglieds; das App-Backend
// bekommt keine Mailadressen.
//
// Der Client folgt keinen Weiterleitungen und verbindet sich nur mit Adressen, die die
// Rückruf-Regeln erlauben (app_callback_policy.go, geprüft nach der DNS-Auflösung).
// Antwortet das Backend nicht rechtzeitig (5 s je Aufruf, 8 s für eine Aktion mit
// Prüfung) oder mit 5xx: 503. Weist es den Aufruf zurück (3xx/4xx, kein JSON-Array):
// 502 mit Logeintrag.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

var (
	errCallbackUnavailable = errors.New("app backend unavailable")
	errCallbackRejected    = errors.New("app backend rejected the call")
)

const appCallbackActionTimeout = 8 * time.Second

// newAppCallbackClient returns the HTTP client for callbacks: 5 s timeout, no proxy, no
// redirects (headers and token would go along), and a dialer that checks the resolved
// address against the policy.
func newAppCallbackClient(policy AppCallbackPolicy) *http.Client {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			d := net.Dialer{
				Timeout: 5 * time.Second,
				Control: func(_, address string, _ syscall.RawConn) error {
					return policy.dialAllowed(host, address)
				},
			}
			return d.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       60 * time.Second,
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// SetAppCallbackPolicy sets the rules for callback addresses (default: https to public
// addresses only).
func (h *MemberPortalHandler) SetAppCallbackPolicy(p AppCallbackPolicy) {
	h.appCallbackPolicy = p
	h.appCallbackClient = newAppCallbackClient(p)
}

func (h *MemberPortalHandler) callbackClient() *http.Client {
	if h.appCallbackClient == nil {
		h.SetAppCallbackPolicy(AppCallbackPolicy{})
	}
	return h.appCallbackClient
}

// flexID accepts a JSON number or string as id.
type flexID string

func (f *flexID) UnmarshalJSON(b []byte) error {
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexID(n.String())
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*f = flexID(s)
	return nil
}

type portalPairing struct {
	ID          string `json:"id"`
	PairingCode string `json:"pairing_code"`
	DeviceLabel string `json:"device_label"`
	RequestedAt string `json:"requested_at"`
}

type portalDevice struct {
	ID          string `json:"id"`
	DeviceLabel string `json:"device_label"`
	CreatedAt   string `json:"created_at"`
	LastUsedAt  string `json:"last_used_at"`
}

// appCallback performs one call to the backend. out (a pointer to a slice) is decoded on
// 200 and must be a JSON array. Network errors, timeouts and 5xx give
// errCallbackUnavailable, a 200 without a JSON array errCallbackRejected; other statuses
// are returned as they are.
func appCallback(ctx context.Context, client *http.Client, cb *repository.AppBackendCallback, method, path string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(cb.BaseURL, "/")+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+cb.Token)
	req.Header.Set("X-Service-Token", cb.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		slog.Warn("app callback: backend not reachable", "method", method, "path", callbackLogPath(path), "error", err)
		return 0, errCallbackUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		_, _ = io.Copy(io.Discard, resp.Body)
		slog.Warn("app callback: backend error", "method", method, "path", callbackLogPath(path), "status", resp.StatusCode)
		return resp.StatusCode, errCallbackUnavailable
	}
	if out != nil && resp.StatusCode == http.StatusOK {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		trimmed := strings.TrimSpace(string(body))
		if err != nil || !strings.HasPrefix(trimmed, "[") {
			slog.Warn("app callback: response is not a JSON array", "method", method, "path", callbackLogPath(path))
			return resp.StatusCode, errCallbackRejected
		}
		if err := json.Unmarshal([]byte(trimmed), out); err != nil {
			slog.Warn("app callback: invalid JSON", "method", method, "path", callbackLogPath(path), "error", err)
			return resp.StatusCode, errCallbackRejected
		}
		return resp.StatusCode, nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

// callbackLogPath strips the query (member_ref) for log entries.
func callbackLogPath(p string) string {
	if i := strings.IndexByte(p, '?'); i >= 0 {
		return p[:i]
	}
	return p
}

// listStatusError maps a non-200 status of a list call: 3xx/4xx mean the backend
// rejected the call (wrong token, wrong address), logged and answered as 502.
func listStatusError(path string, st int) error {
	slog.Warn("app callback: unexpected status", "path", path, "status", st)
	return errCallbackRejected
}

func callbackPairings(ctx context.Context, client *http.Client, cb *repository.AppBackendCallback, memberRef string) ([]portalPairing, error) {
	var raw []struct {
		ID          flexID `json:"id"`
		PairingCode string `json:"pairingCode"`
		DeviceLabel string `json:"deviceLabel"`
		RequestedAt string `json:"requestedAt"`
	}
	st, err := appCallback(ctx, client, cb, http.MethodGet, "/internal/pairings?member_ref="+url.QueryEscape(memberRef), &raw)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, listStatusError("/internal/pairings", st)
	}
	out := make([]portalPairing, 0, len(raw))
	for _, p := range raw {
		out = append(out, portalPairing{ID: string(p.ID), PairingCode: p.PairingCode, DeviceLabel: p.DeviceLabel, RequestedAt: p.RequestedAt})
	}
	return out, nil
}

func callbackDevices(ctx context.Context, client *http.Client, cb *repository.AppBackendCallback, memberRef string) ([]portalDevice, error) {
	var raw []struct {
		ID          flexID `json:"id"`
		DeviceLabel string `json:"deviceLabel"`
		CreatedAt   string `json:"createdAt"`
		LastUsedAt  string `json:"lastUsedAt"`
	}
	st, err := appCallback(ctx, client, cb, http.MethodGet, "/internal/sessions?member_ref="+url.QueryEscape(memberRef), &raw)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, listStatusError("/internal/sessions", st)
	}
	out := make([]portalDevice, 0, len(raw))
	for _, d := range raw {
		out = append(out, portalDevice{ID: string(d.ID), DeviceLabel: d.DeviceLabel, CreatedAt: d.CreatedAt, LastUsedAt: d.LastUsedAt})
	}
	return out, nil
}

// appCallbackFor returns the callback of the member's organization; writes 404 when the
// app interface is off or no backend with callback exists, 503 on other errors.
func (h *MemberPortalHandler) appCallbackFor(w http.ResponseWriter, r *http.Request, eegID uuid.UUID) (*repository.AppBackendCallback, bool) {
	if !h.appConnect.Enabled || h.appBackends == nil {
		jsonError(w, "not found", http.StatusNotFound)
		return nil, false
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil || eeg == nil {
		slog.Error("app callback: EEG lookup failed", "error", err, "eeg_id", eegID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return nil, false
	}
	cb, err := h.appBackends.ActiveCallback(r.Context(), eeg.OrganizationID)
	if errors.Is(err, repository.ErrAppBackendNotFound) {
		jsonError(w, "device management not configured", http.StatusNotFound)
		return nil, false
	}
	if err != nil {
		slog.Error("app callback: load backend", "error", err)
		jsonError(w, "device management unavailable", http.StatusServiceUnavailable)
		return nil, false
	}
	// Auch gespeicherte Adressen gelten nur, solange sie den Regeln entsprechen.
	if _, err := h.appCallbackPolicy.CheckURL(cb.BaseURL); err != nil {
		slog.Error("app callback: stored callback address not allowed", "error", err, "organization_id", eeg.OrganizationID)
		jsonError(w, "device management misconfigured", http.StatusBadGateway)
		return nil, false
	}
	return cb, true
}

// writeCallbackError answers 502 if the backend rejected the call, else 503.
func writeCallbackError(w http.ResponseWriter, err error) {
	if errors.Is(err, errCallbackRejected) {
		jsonError(w, "device management rejected the request", http.StatusBadGateway)
		return
	}
	jsonError(w, "device management unavailable", http.StatusServiceUnavailable)
}

// GetAppPairings handles GET /api/v1/public/portal/app/pairings — open connection requests.
func (h *MemberPortalHandler) GetAppPairings(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	cb, ok := h.appCallbackFor(w, r, eegID)
	if !ok {
		return
	}
	items, err := callbackPairings(r.Context(), h.callbackClient(), cb, memberID.String())
	if err != nil {
		writeCallbackError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, items)
}

// ConfirmAppPairing handles POST /api/v1/public/portal/app/pairings/{pairingID}/confirm.
func (h *MemberPortalHandler) ConfirmAppPairing(w http.ResponseWriter, r *http.Request) {
	h.appPairingAction(w, r, "confirm")
}

// RejectAppPairing handles POST /api/v1/public/portal/app/pairings/{pairingID}/reject.
func (h *MemberPortalHandler) RejectAppPairing(w http.ResponseWriter, r *http.Request) {
	h.appPairingAction(w, r, "reject")
}

func (h *MemberPortalHandler) appPairingAction(w http.ResponseWriter, r *http.Request, action string) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "pairingID"))
	if id == "" || len(id) > 64 {
		jsonError(w, "invalid pairing id", http.StatusBadRequest)
		return
	}
	// A departed member must not open a new app connection (same rule as login-token
	// resolve); rejecting a pending request stays possible.
	if action == "confirm" {
		member, err := h.memberRepo.GetByID(r.Context(), memberID)
		if err != nil || member == nil {
			slog.Error("app pairing: member lookup failed", "error", err, "member_id", memberID)
			jsonError(w, "query error", http.StatusInternalServerError)
			return
		}
		if member.Status == "INACTIVE" {
			jsonError(w, "member is not active", http.StatusForbidden)
			return
		}
	}
	cb, ok := h.appCallbackFor(w, r, eegID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), appCallbackActionTimeout)
	defer cancel()
	client := h.callbackClient()
	items, err := callbackPairings(ctx, client, cb, memberID.String())
	if err != nil {
		writeCallbackError(w, err)
		return
	}
	var matched *portalPairing
	for i := range items {
		if items[i].ID == id {
			matched = &items[i]
			break
		}
	}
	if matched == nil {
		jsonError(w, "pairing not found", http.StatusNotFound)
		return
	}
	st, err := appCallback(ctx, client, cb, http.MethodPost,
		"/internal/pairings/"+url.PathEscape(id)+"/"+action+"?member_ref="+url.QueryEscape(memberID.String()), nil)
	if err != nil {
		writeCallbackError(w, err)
		return
	}
	switch st {
	case http.StatusNoContent, http.StatusOK:
		if action == "confirm" {
			go h.notifyAppDevice(eegID, memberID, matched.DeviceLabel, true, time.Now())
		}
		w.WriteHeader(http.StatusNoContent)
	case http.StatusNotFound, http.StatusForbidden:
		jsonError(w, "pairing not found or no longer open", http.StatusNotFound)
	case http.StatusGone:
		jsonError(w, "pairing expired", http.StatusGone)
	default:
		slog.Warn("app callback: unexpected status", "path", "/internal/pairings/{id}/"+action, "status", st)
		writeCallbackError(w, errCallbackRejected)
	}
}

// GetAppDevices handles GET /api/v1/public/portal/app/devices — connected devices.
func (h *MemberPortalHandler) GetAppDevices(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	cb, ok := h.appCallbackFor(w, r, eegID)
	if !ok {
		return
	}
	items, err := callbackDevices(r.Context(), h.callbackClient(), cb, memberID.String())
	if err != nil {
		writeCallbackError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, items)
}

// RevokeAppDevice handles DELETE /api/v1/public/portal/app/devices/{deviceID}; takes
// effect immediately at the backend.
func (h *MemberPortalHandler) RevokeAppDevice(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "deviceID"))
	if id == "" || len(id) > 64 {
		jsonError(w, "invalid device id", http.StatusBadRequest)
		return
	}
	cb, ok := h.appCallbackFor(w, r, eegID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), appCallbackActionTimeout)
	defer cancel()
	client := h.callbackClient()
	items, err := callbackDevices(ctx, client, cb, memberID.String())
	if err != nil {
		writeCallbackError(w, err)
		return
	}
	var matched *portalDevice
	for i := range items {
		if items[i].ID == id {
			matched = &items[i]
			break
		}
	}
	if matched == nil {
		jsonError(w, "device not found", http.StatusNotFound)
		return
	}
	st, err := appCallback(ctx, client, cb, http.MethodDelete,
		"/internal/sessions/"+url.PathEscape(id)+"?member_ref="+url.QueryEscape(memberID.String()), nil)
	if err != nil {
		writeCallbackError(w, err)
		return
	}
	switch st {
	case http.StatusNoContent, http.StatusOK:
		go h.notifyAppDevice(eegID, memberID, matched.DeviceLabel, false, time.Now())
		w.WriteHeader(http.StatusNoContent)
	case http.StatusNotFound, http.StatusForbidden:
		jsonError(w, "device not found", http.StatusNotFound)
	default:
		slog.Warn("app callback: unexpected status", "path", "/internal/sessions/{id}", "status", st)
		writeCallbackError(w, errCallbackRejected)
	}
}

// notifyAppDevice mails the member that a device was connected or disconnected, so a
// connection made under pressure (e.g. a code read out on the phone) is noticed and
// can be undone. No codes, no tokens, no login link — only the portal address.
func (h *MemberPortalHandler) notifyAppDevice(eegID, memberID uuid.UUID, deviceLabel string, connected bool, at time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	eeg, err := h.eegRepo.GetByIDInternal(ctx, eegID)
	if err != nil || eeg == nil || eeg.SMTPHost == "" || eeg.IsDemo {
		return
	}
	member, err := h.memberRepo.GetByID(ctx, memberID)
	if err != nil || member == nil || strings.TrimSpace(member.Email) == "" {
		return
	}
	subject, body := appDeviceMail(eeg.DisplayNameOrName(), strings.TrimSpace(member.Name1+" "+member.Name2),
		deviceLabel, portalLoginURL(eeg.PortalBaseURL), h.mailSignature(eeg.ID), connected, at)
	msg := []byte(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), member.Email, subject) +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		body)
	cfg := invoice.SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}
	emailType := "app_device_connected"
	if !connected {
		emailType = "app_device_revoked"
	}
	mid := memberID
	if err := invoice.SendLogged(ctx, h.emailLogRepo, cfg, eeg.ID, emailType, member.Email, subject, &mid, nil, msg); err != nil {
		slog.Warn("app device mail failed", "type", emailType, "member_id", mid.String(), "error", err)
	}
}

// portalLoginURL returns <scheme>://<host>/portal for a valid portal_base_url, else "".
func portalLoginURL(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/portal"
}

// appDeviceMail returns subject and plain-text body of the device mail; at is the time of
// the confirmation or disconnection. Without portalURL the mail names the portal without a link.
func appDeviceMail(eegName, name, deviceLabel, portalURL, signature string, connected bool, at time.Time) (string, string) {
	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		loc = time.UTC
	}
	when := at.In(loc)
	portalRef := "\n\n" + portalURL
	if portalURL == "" {
		portalRef = ""
	}
	if strings.TrimSpace(deviceLabel) == "" {
		deviceLabel = "Unbekanntes Gerät"
	}
	if name == "" {
		name = "Mitglied"
	}
	zeit := when.Format("02.01.2006, 15:04") + " Uhr"
	if connected {
		subject := "Neues Gerät mit Ihrem Mitgliederkonto verbunden"
		body := fmt.Sprintf(`Sehr geehrte/r %s,

soeben wurde ein neues Gerät mit Ihrem Mitgliederkonto bei %s verbunden:

Gerät: %s
Zeitpunkt: %s

Waren Sie das, ist alles in Ordnung und Sie müssen nichts tun.

Waren Sie das nicht, zum Beispiel weil Sie jemand am Telefon gebeten hat, einen Code vorzulesen oder eine Verbindung zu bestätigen, dann trennen Sie das Gerät bitte sofort im Mitgliederportal unter „App verbinden“.%s

Ihre Energiegemeinschaft fragt Sie nie am Telefon nach einem Code.

Mit freundlichen Grüßen
%s`, name, eegName, deviceLabel, zeit, portalRef, signature)
		return subject, body
	}
	subject := "Gerät von Ihrem Mitgliederkonto getrennt"
	body := fmt.Sprintf(`Sehr geehrte/r %s,

das folgende Gerät wurde von Ihrem Mitgliederkonto bei %s getrennt:

Gerät: %s
Zeitpunkt: %s

Waren Sie das, ist alles in Ordnung. Waren Sie das nicht, wenden Sie sich bitte an Ihre Energiegemeinschaft.%s

Mit freundlichen Grüßen
%s`, name, eegName, deviceLabel, zeit, portalRef, signature)
	return subject, body
}
