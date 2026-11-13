package serviceapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/crypto"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// Ereignisse, die die Service-API auslöst.
const (
	EventRunQueued    = "billing_run.queued"
	EventRunCompleted = "billing_run.completed" // Entwurf fertig berechnet
	EventRunFinalized = "billing_run.finalized"
	EventRunFailed    = "billing_run.failed"
	EventRunSent      = "billing_run.sent" // Versand eines Laufs abgeschlossen (Zusammenfassung)
	EventInvoiceSent  = "invoice.sent"
	EventInvoicePaid  = "invoice.paid"
	EventInvoiceRet   = "invoice.returned"
	EventTest         = "webhook.test"
)

var webhookEvents = []string{EventRunQueued, EventRunCompleted, EventRunFinalized, EventRunFailed, EventRunSent, EventInvoiceSent, EventInvoicePaid, EventInvoiceRet, EventTest}

// WebhookDeps sind die Abhängigkeiten der Webhook-Funktionen.
type WebhookDeps struct {
	Repo *repository.ServiceWebhookRepository
	// Key verschlüsselt die Secrets (CREDENTIAL_ENCRYPTION_KEY).
	Key []byte
	// AllowPrivate erlaubt http:// und private Zieladressen (nur Entwicklung/Tests).
	AllowPrivate bool
	client       *http.Client
}

// NewWebhookDeps erzeugt die Abhängigkeiten inkl. SSRF-geschütztem HTTP-Client (keine Redirects, Ziel-IP-Prüfung beim Verbinden).
func NewWebhookDeps(repo *repository.ServiceWebhookRepository, key []byte, allowPrivate bool) *WebhookDeps {
	w := &WebhookDeps{Repo: repo, Key: key, AllowPrivate: allowPrivate}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	w.client = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				for _, ip := range ips {
					if !allowPrivate && blockedIP(ip.IP) {
						continue
					}
					return dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				}
				return nil, errors.New("Zieladresse nicht erlaubt (privates/lokales Netz)")
			},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return w
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// blockedIP meldet Adressen, an die niemals zugestellt wird (Loopback, privat, Link-Local inkl. Metadaten-Dienst, CGNAT, Multicast).
func blockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		ip.IsUnspecified() || cgnat.Contains(ip)
}

// validateWebhookURL prüft eine Ziel-URL (HTTPS, keine Zugangsdaten, kein Literal aus privatem Netz).
func validateWebhookURL(raw string, allowPrivate bool) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "keine gültige URL"
	}
	if len(raw) > 2000 {
		return "höchstens 2000 Zeichen"
	}
	if u.Scheme != "https" && !(allowPrivate && u.Scheme == "http") {
		return "nur https erlaubt"
	}
	if u.User != nil {
		return "keine Zugangsdaten in der URL"
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !allowPrivate && blockedIP(ip) {
		return "Zieladresse nicht erlaubt (privates/lokales Netz)"
	}
	if strings.EqualFold(u.Hostname(), "localhost") && !allowPrivate {
		return "Zieladresse nicht erlaubt (privates/lokales Netz)"
	}
	return ""
}

// signPayload bildet die Signatur "t=<unix>,v1=<hex(HMAC_SHA256(secret, t + "." + body))>".
func signPayload(secret string, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// retryDelay: Wartezeit nach dem n-ten fehlgeschlagenen Versuch (1 min, 5 min, 30 min, 2 h, 6 h); ok=false = aufgeben.
func retryDelay(attempt int) (time.Duration, bool) {
	delays := []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}
	if attempt < 1 || attempt > len(delays) {
		return 0, false
	}
	return delays[attempt-1], true
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(b), nil
}

type eventEnvelope struct {
	ID        uuid.UUID      `json:"id"`
	Event     string         `json:"event"`
	CreatedAt time.Time      `json:"created_at"`
	EegID     uuid.UUID      `json:"eeg_id"`
	Data      map[string]any `json:"data"`
}

// emit reiht ein Ereignis für alle passenden Endpunkte der Organisation ein (Fehler werden nur protokolliert —
// ein Webhook-Problem darf nie die Hauptaktion scheitern lassen).
func (d *Deps) emit(ctx context.Context, orgID, eegID uuid.UUID, event string, data map[string]any) {
	if d.Webhooks == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	hooks, err := d.Webhooks.Repo.MatchingForEvent(ctx, orgID, eegID, event)
	if err != nil {
		slog.Error("webhook: lookup failed", "event", event, "error", err)
		return
	}
	if len(hooks) == 0 {
		return
	}
	d.enqueue(ctx, hooks, eegID, event, data)
}

func (d *Deps) enqueue(ctx context.Context, hooks []repository.ServiceWebhook, eegID uuid.UUID, event string, data map[string]any) {
	env := eventEnvelope{ID: uuid.New(), Event: event, CreatedAt: time.Now().UTC(), EegID: eegID, Data: data}
	payload, _ := json.Marshal(env)
	for _, h := range hooks {
		dl := &repository.WebhookDelivery{WebhookID: h.ID, EventID: env.ID, EegID: eegID, Event: event, Payload: payload}
		if err := d.Webhooks.Repo.EnqueueDelivery(ctx, dl); err != nil {
			slog.Error("webhook: enqueue failed", "webhook_id", h.ID, "error", err)
		}
	}
}

// RunWebhookDispatcher stellt fällige Zustellungen zu (at least once, mit Backoff).
func (d *Deps) RunWebhookDispatcher(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	purge := time.NewTicker(6 * time.Hour)
	defer purge.Stop()
	for {
		due, err := d.Webhooks.Repo.ClaimDue(ctx, 20)
		if err != nil {
			slog.Error("webhook: claim failed", "error", err)
		}
		for _, dl := range due {
			d.deliver(ctx, dl)
		}
		if len(due) == 20 {
			continue // weiter abarbeiten, ohne zu warten
		}
		select {
		case <-ctx.Done():
			return
		case <-purge.C:
			d.Webhooks.Repo.PurgeOld(ctx)
		case <-t.C:
		}
	}
}

func (d *Deps) deliver(ctx context.Context, dl repository.WebhookDelivery) {
	hook, err := d.Webhooks.Repo.GetHookByID(ctx, dl.WebhookID)
	if err != nil {
		_ = d.Webhooks.Repo.MarkAttempt(ctx, dl.ID, dl.Attempt, "failed", nil, "Endpunkt existiert nicht mehr", nil)
		return
	}
	attempt := dl.Attempt + 1
	status, code, errMsg := d.post(ctx, hook, dl)
	if status == "delivered" {
		_ = d.Webhooks.Repo.MarkAttempt(ctx, dl.ID, attempt, "delivered", code, "", nil)
		return
	}
	if delay, ok := retryDelay(attempt); ok {
		next := time.Now().Add(delay)
		_ = d.Webhooks.Repo.MarkAttempt(ctx, dl.ID, attempt, "pending", code, errMsg, &next)
		return
	}
	_ = d.Webhooks.Repo.MarkAttempt(ctx, dl.ID, attempt, "failed", code, errMsg, nil)
}

// post sendet die Nachricht; Rückgabe: "delivered" bei 2xx, sonst "retry".
func (d *Deps) post(ctx context.Context, hook *repository.ServiceWebhook, dl repository.WebhookDelivery) (string, *int, string) {
	if msg := validateWebhookURL(hook.URL, d.Webhooks.AllowPrivate); msg != "" {
		return "retry", nil, msg
	}
	secret, err := crypto.Decrypt(d.Webhooks.Key, hook.SecretEnc)
	if err != nil {
		return "retry", nil, "Secret nicht entschlüsselbar"
	}
	now := time.Now()
	body := []byte(dl.Payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return "retry", nil, "ungültige URL"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "eeg-service-webhook/1")
	req.Header.Set("X-Webhook-Id", dl.ID.String())
	req.Header.Set("X-Webhook-Event", dl.Event)
	req.Header.Set("X-Webhook-Signature", signPayload(secret, now, body))
	if hook.PrevSecretEnc != nil && hook.PrevSecretUntil != nil && now.Before(*hook.PrevSecretUntil) {
		if prev, err := crypto.Decrypt(d.Webhooks.Key, *hook.PrevSecretEnc); err == nil {
			req.Header.Set("X-Webhook-Signature-Previous", signPayload(prev, now, body))
		}
	}
	resp, err := d.Webhooks.client.Do(req)
	if err != nil {
		return "retry", nil, truncate("Verbindung fehlgeschlagen: "+err.Error(), 300)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	code := resp.StatusCode
	if code >= 200 && code < 300 {
		return "delivered", &code, ""
	}
	return "retry", &code, fmt.Sprintf("HTTP %d", code)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ---- Verwaltung ----

type webhookView struct {
	ID                 string     `json:"id"`
	URL                string     `json:"url"`
	EegID              *string    `json:"eeg_id"`
	Events             []string   `json:"events"`
	Active             bool       `json:"active"`
	CreatedAt          time.Time  `json:"created_at"`
	LastDeliveryStatus string     `json:"last_delivery_status"`
	Secret             string     `json:"secret,omitempty"`
	SecretValidUntil   *time.Time `json:"previous_secret_valid_until,omitempty"`
}

func toWebhookView(h repository.ServiceWebhook) webhookView {
	v := webhookView{ID: h.ID.String(), URL: h.URL, Events: h.Events, Active: h.Active, CreatedAt: h.CreatedAt, LastDeliveryStatus: h.LastStatus}
	if h.EegID != nil {
		s := h.EegID.String()
		v.EegID = &s
	}
	if h.PrevSecretUntil != nil && time.Now().Before(*h.PrevSecretUntil) {
		v.SecretValidUntil = h.PrevSecretUntil
	}
	return v
}

// hookVisible: der Schlüssel darf den Endpunkt sehen/ändern (Organisation + EEG-Bindung; org-weite Endpunkte nur ungebundenen Schlüsseln).
func hookVisible(p *Principal, h *repository.ServiceWebhook) bool {
	if h.OrganizationID != p.Key.OrganizationID {
		return false
	}
	if p.Key.EegID == nil {
		return true
	}
	return h.EegID != nil && *h.EegID == *p.Key.EegID
}

func validateEvents(events []string) []FieldError {
	if len(events) == 0 {
		return []FieldError{{Field: "events", Message: "mindestens ein Ereignis erforderlich"}}
	}
	var errs []FieldError
	for i, e := range events {
		if !oneOf(e, webhookEvents) {
			errs = append(errs, FieldError{Field: fmt.Sprintf("events[%d]", i), Message: "unbekanntes Ereignis; erlaubt: " + strings.Join(webhookEvents, ", ")})
		}
	}
	return errs
}

func (d *Deps) hookFromRequest(w http.ResponseWriter, r *http.Request) (*repository.ServiceWebhook, bool) {
	p := PrincipalFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "webhookId"))
	if err == nil {
		var h *repository.ServiceWebhook
		if h, err = d.Webhooks.Repo.Get(r.Context(), p.Key.OrganizationID, id); err == nil && hookVisible(p, h) {
			return h, true
		}
	}
	WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Webhook nicht gefunden")
	return nil, false
}

func (d *Deps) listWebhooks(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	hooks, err := d.Webhooks.Repo.ListByOrg(r.Context(), p.Key.OrganizationID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	items := []webhookView{}
	for i := range hooks {
		if hookVisible(p, &hooks[i]) {
			items = append(items, toWebhookView(hooks[i]))
		}
	}
	writeJSON(w, http.StatusOK, Page[webhookView]{Items: items})
}

type webhookRequest struct {
	URL    *string   `json:"url"`
	EegID  *string   `json:"eeg_id"`
	Events *[]string `json:"events"`
	Active *bool     `json:"active"`
}

func (d *Deps) createWebhook(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var req webhookRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	var errs []FieldError
	if req.URL == nil {
		errs = append(errs, FieldError{Field: "url", Message: "erforderlich"})
	} else if msg := validateWebhookURL(*req.URL, d.Webhooks.AllowPrivate); msg != "" {
		errs = append(errs, FieldError{Field: "url", Message: msg})
	}
	if req.Events == nil {
		errs = append(errs, FieldError{Field: "events", Message: "erforderlich"})
	} else {
		errs = append(errs, validateEvents(*req.Events)...)
	}
	var eegID *uuid.UUID
	if req.EegID != nil && *req.EegID != "" {
		id, err := uuid.Parse(*req.EegID)
		if err != nil || !p.AllowsEEG(id) {
			errs = append(errs, FieldError{Field: "eeg_id", Message: "unbekannte EEG"})
		} else {
			eegID = &id
		}
	}
	if p.Key.EegID != nil { // gebundener Schlüssel: Endpunkt gehört immer zu seiner EEG
		eegID = p.Key.EegID
	}
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	secret, err := newSecret()
	if err == nil {
		var enc string
		if enc, err = crypto.Encrypt(d.Webhooks.Key, secret); err == nil {
			h := &repository.ServiceWebhook{OrganizationID: p.Key.OrganizationID, EegID: eegID, URL: *req.URL, Events: *req.Events,
				Active: req.Active == nil || *req.Active, SecretEnc: enc}
			if err = d.Webhooks.Repo.Create(r.Context(), h); err == nil {
				v := toWebhookView(*h)
				v.Secret = secret // nur in dieser Antwort
				writeJSON(w, http.StatusCreated, v)
				return
			}
			if errors.Is(err, pgx.ErrNoRows) {
				WriteValidation(w, r, []FieldError{{Field: "eeg_id", Message: "unbekannte EEG"}})
				return
			}
		}
	}
	WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
}

func (d *Deps) patchWebhook(w http.ResponseWriter, r *http.Request) {
	h, ok := d.hookFromRequest(w, r)
	if !ok {
		return
	}
	var req webhookRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if req.EegID != nil {
		WriteValidation(w, r, []FieldError{{Field: "eeg_id", Message: "nachträglich nicht änderbar (Endpunkt neu anlegen)"}})
		return
	}
	var errs []FieldError
	if req.URL != nil {
		if msg := validateWebhookURL(*req.URL, d.Webhooks.AllowPrivate); msg != "" {
			errs = append(errs, FieldError{Field: "url", Message: msg})
		} else {
			h.URL = *req.URL
		}
	}
	if req.Events != nil {
		if e := validateEvents(*req.Events); len(e) > 0 {
			errs = append(errs, e...)
		} else {
			h.Events = *req.Events
		}
	}
	if req.Active != nil {
		h.Active = *req.Active
	}
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	if err := d.Webhooks.Repo.Update(r.Context(), h); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	writeJSON(w, http.StatusOK, toWebhookView(*h))
}

func (d *Deps) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	h, ok := d.hookFromRequest(w, r)
	if !ok {
		return
	}
	if err := d.Webhooks.Repo.Delete(r.Context(), h.OrganizationID, h.ID); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Deps) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	h, ok := d.hookFromRequest(w, r)
	if !ok {
		return
	}
	secret, err := newSecret()
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	enc, err := crypto.Encrypt(d.Webhooks.Key, secret)
	until := time.Now().Add(24 * time.Hour)
	if err == nil {
		err = d.Webhooks.Repo.RotateSecret(r.Context(), h.OrganizationID, h.ID, enc, until)
	}
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	v := toWebhookView(*h)
	v.Secret, v.SecretValidUntil = secret, &until
	writeJSON(w, http.StatusOK, v)
}

func (d *Deps) testWebhook(w http.ResponseWriter, r *http.Request) {
	h, ok := d.hookFromRequest(w, r)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	var eegID uuid.UUID
	switch {
	case h.EegID != nil:
		eegID = *h.EegID
	default:
		eegs, err := d.accessibleEEGs(r)
		if err != nil || len(eegs) == 0 {
			WriteProblem(w, r, http.StatusUnprocessableEntity, CodeValidationFailed, "Kein Test möglich", "Keine EEG zugänglich")
			return
		}
		eegID = eegs[0].ID
	}
	d.enqueue(r.Context(), []repository.ServiceWebhook{*h}, eegID, EventTest, map[string]any{"message": "Testereignis", "key_name": p.Key.Name})
	w.WriteHeader(http.StatusAccepted)
}

type deliveryView struct {
	ID            string     `json:"id"`
	EventID       string     `json:"event_id"`
	Event         string     `json:"event"`
	Attempt       int        `json:"attempt"`
	Status        string     `json:"status"`
	HTTPStatus    *int       `json:"http_status"`
	Error         string     `json:"error,omitempty"`
	NextAttemptAt *time.Time `json:"next_attempt_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

func (d *Deps) listDeliveries(w http.ResponseWriter, r *http.Request) {
	h, ok := d.hookFromRequest(w, r)
	if !ok {
		return
	}
	list, err := d.Webhooks.Repo.ListDeliveries(r.Context(), h.ID, 200)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	items := make([]deliveryView, 0, len(list))
	for _, x := range list {
		items = append(items, deliveryView{ID: x.ID.String(), EventID: x.EventID.String(), Event: x.Event, Attempt: x.Attempt, Status: x.Status,
			HTTPStatus: x.HTTPStatus, Error: x.Error, NextAttemptAt: x.NextAttemptAt, CreatedAt: x.CreatedAt})
	}
	writeJSON(w, http.StatusOK, Page[deliveryView]{Items: items})
}

func (d *Deps) redeliver(w http.ResponseWriter, r *http.Request) {
	h, ok := d.hookFromRequest(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "deliveryId"))
	if err == nil {
		err = d.Webhooks.Repo.Requeue(r.Context(), h.ID, id)
	}
	if errors.Is(err, repository.ErrNotFound) || err != nil && strings.Contains(err.Error(), "invalid") {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Zustellung nicht gefunden")
		return
	}
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
