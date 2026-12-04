package serviceapi

import (
	"net/http"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// Deps bündelt die Abhängigkeiten der Service-API.
type Deps struct {
	Keys  KeyStore
	Idem  IdempotencyStore
	Audit AuditStore
	EEGs  EEGStore

	// Master ist optional; ohne Stammdaten-Zugriff werden die Stammdaten-Routen nicht registriert.
	Master *MasterData
	// Billing ist optional; ohne Abrechnungs-Abhängigkeiten werden die Läufe-Routen nicht registriert.
	Billing *BillingDeps
	// Webhooks ist optional; ohne Webhook-Abhängigkeiten werden keine Ereignisse zugestellt und die Routen nicht registriert.
	Webhooks *WebhookDeps

	limiter *keyLimiter
}

// NewDeps erzeugt die Abhängigkeiten inkl. Rate-Limiter (Fenster: 1 Minute).
func NewDeps(keys KeyStore, idem IdempotencyStore, audit AuditStore, eegs EEGStore) *Deps {
	return &Deps{Keys: keys, Idem: idem, Audit: audit, EEGs: eegs, limiter: newKeyLimiter(time.Minute)}
}

// Mount registriert die Service-API unter /api/v1/service.
func Mount(r chi.Router, d *Deps) {
	r.Route("/api/v1/service", func(r chi.Router) {
		r.Use(d.authenticate)
		r.Use(d.audit)
		r.Use(d.idempotency)

		r.Get("/ping", d.ping)
		r.With(require(ScopeMasterRead)).Get("/eegs", d.listEEGs)
		r.With(require(ScopeMasterRead)).Get("/eegs/{eegId}", d.getEEG)

		if d.Master != nil {
			r.Route("/eegs/{eegId}/members", func(r chi.Router) {
				r.With(require(ScopeMasterRead)).Get("/", d.listMembers)
				r.With(require(ScopeMasterWrite)).Put("/", d.bulkMembers)
				r.With(require(ScopeMasterRead)).Get("/{memberExternalId}", d.getMember)
				r.With(require(ScopeMasterWrite)).Put("/{memberExternalId}", d.putMember)
				r.With(require(ScopeMasterWrite)).Delete("/{memberExternalId}", d.deactivateMember)
			})
			r.With(require(ScopeMasterRead)).Get("/eegs/{eegId}/sync-state", d.syncState)
			r.With(require(ScopeMasterWrite)).Patch("/eegs/{eegId}", d.patchEEG)

			if d.Webhooks != nil {
				r.Route("/webhooks", func(r chi.Router) {
					r.Use(require(ScopeWebhooksManage))
					r.Get("/", d.listWebhooks)
					r.Post("/", d.createWebhook)
					r.Patch("/{webhookId}", d.patchWebhook)
					r.Delete("/{webhookId}", d.deleteWebhook)
					r.Post("/{webhookId}/rotate-secret", d.rotateWebhookSecret)
					r.Post("/{webhookId}/test", d.testWebhook)
					r.Get("/{webhookId}/deliveries", d.listDeliveries)
					r.Post("/{webhookId}/deliveries/{deliveryId}/redeliver", d.redeliver)
				})
			}

			if d.Billing != nil {
				r.Route("/eegs/{eegId}/billing-runs", func(r chi.Router) {
					r.With(require(ScopeBillingRead)).Get("/", d.listBillingRuns)
					r.With(require(ScopeBillingRun)).Post("/", d.postBillingRun)
					r.With(require(ScopeBillingRead)).Get("/{runId}", d.getBillingRun)
					r.With(require(ScopeBillingRun)).Delete("/{runId}", d.deleteBillingRun)
					r.With(require(ScopeBillingRun)).Post("/{runId}/finalize", d.finalizeBillingRun)
					r.With(require(ScopeBillingRun)).Post("/{runId}/cancel", d.cancelBillingRun)
					r.With(require(ScopeBillingRead)).Get("/{runId}/invoices", d.listRunInvoices)
					r.With(require(ScopeBillingRead)).Get("/{runId}/documents.zip", d.runDocumentsZip)
					r.With(require(ScopeBillingRead)).Get("/{runId}/export.xlsx", d.runExportXLSX)
					r.With(require(ScopeSepaRead)).Get("/{runId}/sepa/direct-debit", d.sepaFile(true))
					r.With(require(ScopeSepaRead)).Get("/{runId}/sepa/credit-transfer", d.sepaFile(false))
					r.With(require(ScopeInvoicesSend)).Post("/{runId}/send", d.sendBillingRun)
				})
				r.Route("/eegs/{eegId}/invoices", func(r chi.Router) {
					r.With(require(ScopeBillingRead)).Get("/", d.listInvoices)
					r.With(require(ScopeBillingRead)).Get("/{invoiceId}", d.getInvoice)
					r.With(require(ScopeBillingRead)).Get("/{invoiceId}/pdf", d.getInvoicePDF)
					r.With(require(ScopeInvoicesSend)).Post("/{invoiceId}/resend", d.resendInvoice)
					r.With(require(ScopePaymentsWrite)).Put("/{invoiceId}/payment", d.putPayment)
					r.With(require(ScopePaymentsWrite)).Put("/{invoiceId}/sepa-return", d.putSepaReturn)
					r.With(require(ScopePaymentsWrite)).Delete("/{invoiceId}/sepa-return", d.deleteSepaReturn)
				})
				r.With(require(ScopePaymentsWrite)).Post("/eegs/{eegId}/payments/camt053", d.postCamt053)
				r.With(require(ScopePaymentsWrite)).Post("/eegs/{eegId}/payments/camt054", d.postCamt054)
			}

			if d.Master.Participations != nil {
				r.With(require(ScopeMasterRead)).Get("/eegs/{eegId}/participations", d.getParticipations)
			}

			if d.Master.Readings != nil {
				r.With(require(ScopeReadingsWrite)).Post("/eegs/{eegId}/readings", d.postReadings)
				r.With(require(ScopeReadingsRead)).Get("/eegs/{eegId}/readings", d.getReadings)
				r.With(require(ScopeReadingsRead)).Get("/eegs/{eegId}/readings/coverage", d.getCoverage)
			}

			if d.Master.Tariffs != nil {
				r.Route("/eegs/{eegId}/tariff-plans", func(r chi.Router) {
					r.With(require(ScopeMasterRead)).Get("/", d.listPlans)
					r.With(require(ScopeMasterRead)).Get("/{planExternalId}", d.getPlan)
					r.With(require(ScopeMasterWrite)).Put("/{planExternalId}", d.putPlan)
					r.With(require(ScopeMasterWrite)).Delete("/{planExternalId}", d.deletePlan)
				})
				r.Route("/eegs/{eegId}/members/{memberExternalId}/individual-tariff", func(r chi.Router) {
					r.With(require(ScopeMasterRead)).Get("/", d.getIndividualTariff)
					r.With(require(ScopeMasterWrite)).Put("/", d.putIndividualTariff)
					r.With(require(ScopeMasterWrite)).Delete("/", d.deleteIndividualTariff)
				})
			}
		}
	})
}

// eegSummary ist die Kurzdarstellung einer EEG.
type eegSummary struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	GemeinschaftTyp string `json:"gemeinschaft_typ"`
	Sandbox         bool   `json:"sandbox"`
}

func toSummary(e domain.EEG) eegSummary {
	return eegSummary{ID: e.ID.String(), Name: e.Name, DisplayName: e.DisplayName,
		GemeinschaftTyp: e.GemeinschaftTyp, Sandbox: e.IsDemo}
}

// accessibleEEGs liefert die EEGs der Organisation, auf die der Schlüssel zugreifen darf,
// stabil sortiert nach (created_at, id).
func (d *Deps) accessibleEEGs(r *http.Request) ([]domain.EEG, error) {
	p := PrincipalFrom(r.Context())
	all, err := d.EEGs.List(r.Context(), p.Key.OrganizationID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.EEG, 0, len(all))
	for _, e := range all {
		if p.AllowsEEG(e.ID) && e.OrganizationID == p.Key.OrganizationID {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out, nil
}

// ping: Verbindungs- und Schlüsseltest (Scopes, zugängliche EEGs).
func (d *Deps) ping(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	eegs, err := d.accessibleEEGs(r)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	type eegRef struct {
		EegID   string `json:"eeg_id"`
		Name    string `json:"name"`
		Sandbox bool   `json:"sandbox"`
	}
	refs := make([]eegRef, 0, len(eegs))
	for _, e := range eegs {
		refs = append(refs, eegRef{EegID: e.ID.String(), Name: e.Name, Sandbox: e.IsDemo})
	}
	scopes := p.Key.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"organisation_id": p.Key.OrganizationID.String(),
		"key_name":        p.Key.Name,
		"scopes":          scopes,
		"eegs":            refs,
	})
}

// listEEGs: zugängliche EEGs, Keyset-paginiert.
func (d *Deps) listEEGs(w http.ResponseWriter, r *http.Request) {
	page, ok := ParsePage(w, r)
	if !ok {
		return
	}
	eegs, err := d.accessibleEEGs(r)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	items := make([]eegSummary, 0, page.Limit)
	var next *string
	var last *domain.EEG
	for i := range eegs {
		e := &eegs[i]
		if page.Cursor != nil && !after(e, *page.Cursor) {
			continue
		}
		if len(items) == page.Limit {
			c := EncodeCursor(Cursor{T: last.CreatedAt, ID: last.ID})
			next = &c
			break
		}
		items = append(items, toSummary(*e))
		last = e
	}
	writeJSON(w, http.StatusOK, Page[eegSummary]{Items: items, NextCursor: next})
}

// after meldet, ob e in der Sortierung (created_at, id) hinter dem Cursor liegt.
func after(e *domain.EEG, c Cursor) bool {
	if !e.CreatedAt.Equal(c.T) {
		return e.CreatedAt.After(c.T)
	}
	return e.ID.String() > c.ID.String()
}

// getEEG: eine EEG (Konfigurationsfelder folgen mit dem Stammdaten-Endpunkt).
func (d *Deps) getEEG(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	if d.Master != nil {
		writeJSON(w, http.StatusOK, toEEGView(eeg))
		return
	}
	writeJSON(w, http.StatusOK, toSummary(*eeg))
}
