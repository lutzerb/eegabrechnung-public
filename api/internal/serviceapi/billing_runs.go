package serviceapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/billing"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	CodeStaleMasterData = "stale_master_data"
	maxRunSpan          = 400 * 24 * time.Hour
	jobTimeout          = 2 * time.Hour
)

// BillingDeps sind die Abhängigkeiten der Abrechnungs-Endpunkte.
type BillingDeps struct {
	Svc      *billing.Service
	Jobs     *repository.ServiceBillingJobRepository
	Runs     *repository.BillingRunRepository
	Invoices *repository.InvoiceRepository
	EmailLog invoice.EmailLogger
}

// BillingRunRequest ist der Body von POST /billing-runs.
type BillingRunRequest struct {
	PeriodStart         string   `json:"period_start"`
	PeriodEnd           string   `json:"period_end"`
	BillingType         string   `json:"billing_type"`
	MemberExternalIDs   []string `json:"member_external_ids"`
	Force               bool     `json:"force"`
	Preview             bool     `json:"preview"`
	AutoFinalize        bool     `json:"auto_finalize"`
	SendInvoices        bool     `json:"send_invoices"`
	RequireSyncChecksum string   `json:"require_sync_checksum"`
}

type runLinks struct {
	Self     string `json:"self"`
	Invoices string `json:"invoices,omitempty"`
}

type runView struct {
	ID                string                    `json:"id"`
	EegID             string                    `json:"eeg_id"`
	Status            string                    `json:"status"`
	PeriodStart       string                    `json:"period_start"`
	PeriodEnd         string                    `json:"period_end"`
	BillingType       string                    `json:"billing_type"`
	MemberExternalIDs []string                  `json:"member_external_ids"`
	AutoFinalize      bool                      `json:"auto_finalize"`
	SendInvoices      bool                      `json:"send_invoices"`
	InvoiceCount      int                       `json:"invoice_count"`
	TotalAmountEur    float64                   `json:"total_amount_eur"`
	ImbalanceWarning  *billing.ImbalanceWarning `json:"imbalance_warning"`
	Warnings          []string                  `json:"warnings,omitempty"`
	Send              *billing.SendAllResult    `json:"send,omitempty"`
	Error             json.RawMessage           `json:"error"`
	CreatedAt         time.Time                 `json:"created_at"`
	StartedAt         *time.Time                `json:"started_at"`
	FinishedAt        *time.Time                `json:"finished_at"`
	Links             runLinks                  `json:"links"`
}

// jobResult ist der in service_billing_jobs.result gespeicherte Ausgang eines Laufs.
type jobResult struct {
	ImbalanceWarning *billing.ImbalanceWarning `json:"imbalance_warning,omitempty"`
	Warnings         []string                  `json:"warnings,omitempty"`
	Send             *billing.SendAllResult    `json:"send,omitempty"`
}

func eegBase(eegID uuid.UUID) string { return "/api/v1/service/eegs/" + eegID.String() }

// runEventData baut die kleine Ereignis-Nutzlast eines Laufs (IDs, Zeitraum, Zähler, Links — keine Dateiinhalte).
func runEventData(j *repository.ServiceBillingJob, extra map[string]any) map[string]any {
	self := eegBase(j.EegID) + "/billing-runs/" + j.ID.String()
	data := map[string]any{
		"billing_run_id": j.ID.String(),
		"period_start":   j.PeriodStart.In(viennaLoc()).Format("2006-01-02"),
		"period_end":     j.PeriodEnd.In(viennaLoc()).Format("2006-01-02"),
		"links":          map[string]string{"self": self, "invoices": self + "/invoices"},
	}
	for k, v := range extra {
		data[k] = v
	}
	return data
}

// emitForEEG löst die Organisation der EEG auf und reiht das Ereignis ein.
func (d *Deps) emitForEEG(ctx context.Context, eegID uuid.UUID, event string, data map[string]any) {
	if d.Webhooks == nil {
		return
	}
	org, err := d.Master.EEGs.OrganizationOf(context.WithoutCancel(ctx), eegID)
	if err != nil {
		slog.Error("webhook: organization lookup", "eeg_id", eegID, "error", err)
		return
	}
	d.emit(ctx, org, eegID, event, data)
}

func (d *Deps) loadRunView(ctx context.Context, j *repository.ServiceBillingJob, extIDs map[uuid.UUID]string) (runView, *domain.BillingRun) {
	v := runView{
		ID: j.ID.String(), EegID: j.EegID.String(), Status: j.Status,
		PeriodStart: j.PeriodStart.In(viennaLoc()).Format("2006-01-02"), PeriodEnd: j.PeriodEnd.In(viennaLoc()).Format("2006-01-02"),
		BillingType: j.BillingType, MemberExternalIDs: []string{}, AutoFinalize: j.AutoFinalize, SendInvoices: j.SendInvoices,
		Error: j.Error, CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
		Links: runLinks{Self: eegBase(j.EegID) + "/billing-runs/" + j.ID.String()},
	}
	if string(v.Error) == "" || string(v.Error) == "null" {
		v.Error = nil
	}
	for _, id := range j.MemberIDs {
		if e, ok := extIDs[id]; ok {
			v.MemberExternalIDs = append(v.MemberExternalIDs, e)
		}
	}
	var res jobResult
	if len(j.Result) > 0 {
		_ = json.Unmarshal(j.Result, &res)
	}
	v.ImbalanceWarning, v.Warnings, v.Send = res.ImbalanceWarning, res.Warnings, res.Send
	if v.Warnings == nil {
		v.Warnings = []string{}
	}
	var run *domain.BillingRun
	if j.Status == "done" && j.BillingRunID != nil {
		if br, err := d.Billing.Runs.GetByID(ctx, *j.BillingRunID); err == nil {
			run = br
			v.Status, v.InvoiceCount, v.TotalAmountEur = br.Status, br.InvoiceCount, br.TotalAmount
			v.Links.Invoices = v.Links.Self + "/invoices"
		}
	}
	return v, run
}

func (d *Deps) problemFromRunError(err error) Problem {
	var overlap *billing.OverlapError
	var gaps *billing.DataGapError
	switch {
	case errors.As(err, &overlap):
		return Problem{Status: http.StatusConflict, Code: CodeOverlap, Title: "Überlappender Abrechnungslauf",
			Detail: overlap.Error(), Extra: map[string]any{"existing_period_start": overlap.Existing.PeriodStart.Format("2006-01-02"),
				"existing_period_end": overlap.Existing.PeriodEnd.Format("2006-01-02")}}
	case errors.As(err, &gaps):
		return Problem{Status: http.StatusUnprocessableEntity, Code: CodeDataGaps, Title: "Messdaten unvollständig",
			Detail: gaps.Error(), Extra: map[string]any{"gaps": gaps.Details}}
	case errors.Is(err, billing.ErrNoReadings):
		return Problem{Status: http.StatusUnprocessableEntity, Code: CodeNoReadings, Title: "Keine Messdaten im Zeitraum", Detail: err.Error()}
	default:
		return Problem{Status: http.StatusInternalServerError, Code: CodeInternal, Title: "Abrechnung fehlgeschlagen",
			Detail: "Interner Fehler bei der Ausführung — bitte Support mit der Lauf-ID kontaktieren"}
	}
}

func problemJSON(p Problem) json.RawMessage {
	p.Type = problemTypeBase + p.Code
	b, _ := json.Marshal(p)
	return b
}

// ---- Worker ----

// RunBillingWorker führt eingereihte Abrechnungsaufträge aus (ein Auftrag je EEG gleichzeitig). Er läuft im
// Service-Container; mehrere Container teilen sich die Warteschlange (SKIP LOCKED).
func (d *Deps) RunBillingWorker(ctx context.Context) {
	if n, err := d.Billing.Jobs.FailInterrupted(ctx, jobTimeout+10*time.Minute,
		problemJSON(Problem{Status: 500, Code: CodeInternal, Title: "Abrechnung unterbrochen", Detail: "Der Prozess wurde während des Laufs beendet"})); err == nil && n > 0 {
		slog.Warn("service billing: marked interrupted jobs as failed", "count", n)
	}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		for {
			j, err := d.Billing.Jobs.ClaimNext(ctx)
			if err != nil {
				slog.Error("service billing: claim failed", "error", err)
				break
			}
			if j == nil {
				break
			}
			d.executeJob(ctx, j)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *Deps) executeJob(parent context.Context, j *repository.ServiceBillingJob) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), jobTimeout)
	defer cancel()
	log := slog.With("job_id", j.ID, "eeg_id", j.EegID)
	log.Info("service billing: start", "period_start", j.PeriodStart, "period_end", j.PeriodEnd)

	fail := func(p Problem) {
		if err := d.Billing.Jobs.MarkFailed(ctx, j.ID, problemJSON(p)); err != nil {
			log.Error("service billing: mark failed", "error", err)
		}
		d.emitForEEG(ctx, j.EegID, EventRunFailed, runEventData(j, map[string]any{"error": map[string]any{"code": p.Code, "title": p.Title, "detail": p.Detail}}))
	}
	res, err := d.Billing.Svc.RunBilling(ctx, j.EegID, billing.RunOptions{
		// Der Zeitraum kommt als TIMESTAMPTZ in UTC aus der Datenbank. Die Belege speichern daraus
		// das Kalenderdatum (Spalte date), daher auf Wiener Zeit zurueckrechnen: sonst wird aus dem
		// 01.10. (Wiener Mitternacht = 30.09. 22:00 UTC) der 30.09.
		PeriodStart: j.PeriodStart.In(viennaLoc()), PeriodEnd: j.PeriodEnd.In(viennaLoc()), MemberIDs: j.MemberIDs, BillingType: j.BillingType, Force: j.Force,
	})
	if err != nil {
		p := d.problemFromRunError(err)
		if p.Code == CodeInternal {
			log.Error("service billing: run failed", "error", err)
		}
		fail(p)
		return
	}
	out := jobResult{ImbalanceWarning: res.ImbalanceWarning, Warnings: res.ExtraMeterWarnings}
	runID := res.BillingRun.ID
	counts := map[string]any{"invoice_count": len(res.Invoices), "total_amount_eur": res.BillingRun.TotalAmount}

	finalized, sendDone := false, false
	if j.AutoFinalize {
		if err := d.Billing.Svc.FinalizeRun(ctx, runID); err != nil {
			log.Error("service billing: finalize failed", "error", err)
			out.Warnings = append(out.Warnings, "Automatisches Finalisieren fehlgeschlagen — Lauf bleibt im Entwurf")
		} else {
			finalized = true
			if j.SendInvoices {
				sr, err := d.Billing.Svc.SendAll(ctx, j.EegID, &runID, "")
				if err != nil {
					log.Error("service billing: send failed", "error", err)
					out.Warnings = append(out.Warnings, "Versand fehlgeschlagen — mit POST …/send wiederholen")
				} else {
					out.Send, sendDone = sr, true
				}
			}
		}
	}
	b, _ := json.Marshal(out)
	if err := d.Billing.Jobs.MarkDone(ctx, j.ID, runID, b); err != nil {
		log.Error("service billing: mark done", "error", err)
		return
	}
	d.emitForEEG(ctx, j.EegID, EventRunCompleted, runEventData(j, counts))
	if finalized {
		d.emitForEEG(ctx, j.EegID, EventRunFinalized, runEventData(j, counts))
	}
	if sendDone {
		d.emitForEEG(ctx, j.EegID, EventRunSent, runEventData(j, map[string]any{"sent": out.Send.Sent, "queued": out.Send.Queued, "skipped": out.Send.Skipped, "failed": out.Send.Failed}))
	}
	log.Info("service billing: done", "billing_run_id", runID, "invoices", len(res.Invoices))
}

// ---- Handler ----

func (d *Deps) externalToMemberIDs(ctx context.Context, eegID uuid.UUID, exts []string) ([]uuid.UUID, []FieldError, map[uuid.UUID]string, error) {
	byID, err := d.Master.Members.ExternalIDs(ctx, eegID)
	if err != nil {
		return nil, nil, nil, err
	}
	byExt := make(map[string]uuid.UUID, len(byID))
	for id, e := range byID {
		byExt[e] = id
	}
	var ids []uuid.UUID
	var errs []FieldError
	seen := map[uuid.UUID]bool{}
	for i, e := range exts {
		id, ok := byExt[e]
		if !ok {
			errs = append(errs, FieldError{Field: fmt.Sprintf("member_external_ids[%d]", i), Message: "Mitglied unbekannt: " + e})
			continue
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, errs, byID, nil
}

func (d *Deps) postBillingRun(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	var req BillingRunRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	var errs []FieldError
	start, err1 := time.ParseInLocation("2006-01-02", req.PeriodStart, viennaLoc())
	end, err2 := time.ParseInLocation("2006-01-02", req.PeriodEnd, viennaLoc())
	if err1 != nil {
		errs = append(errs, FieldError{Field: "period_start", Message: "erforderlich, Format YYYY-MM-DD"})
	}
	if err2 != nil {
		errs = append(errs, FieldError{Field: "period_end", Message: "erforderlich, Format YYYY-MM-DD (inklusive)"})
	}
	if err1 == nil && err2 == nil {
		if end.Before(start) {
			errs = append(errs, FieldError{Field: "period_end", Message: "liegt vor period_start"})
		} else if end.Sub(start) > maxRunSpan {
			errs = append(errs, FieldError{Field: "period_end", Message: "Zeitraum höchstens 400 Tage"})
		}
	}
	if req.BillingType == "" {
		req.BillingType = "all"
	}
	if !oneOf(req.BillingType, []string{"all", "consumption_only", "production_only"}) {
		errs = append(errs, FieldError{Field: "billing_type", Message: "erlaubt: all, consumption_only, production_only"})
	}
	if req.SendInvoices && !req.AutoFinalize {
		errs = append(errs, FieldError{Field: "send_invoices", Message: "setzt auto_finalize voraus (Versand nur für finalisierte Läufe)"})
	}
	if req.Preview && (req.AutoFinalize || req.SendInvoices) {
		errs = append(errs, FieldError{Field: "preview", Message: "Vorschau kann weder finalisieren noch versenden"})
	}
	if req.SendInvoices {
		if msg := sendPrecondition(eeg); msg != "" {
			errs = append(errs, FieldError{Field: "send_invoices", Message: msg})
		}
	}
	memberIDs, merrs, _, err := d.externalToMemberIDs(r.Context(), eeg.ID, req.MemberExternalIDs)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	errs = append(errs, merrs...)
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	end = viennaMidnight(end, 1).Add(-time.Second) // letzter Tag voll (Wiener Kalendertag, auch an 23-/25-Stunden-Tagen)

	if req.RequireSyncChecksum != "" {
		st, err := d.computeSyncState(r, eeg.ID)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
			return
		}
		if cur, _ := st["checksum"].(string); cur != req.RequireSyncChecksum {
			WriteProblem(w, r, http.StatusConflict, CodeStaleMasterData, "Stammdaten haben sich geändert",
				"Die Stammdaten stimmen nicht mehr mit require_sync_checksum überein — erneut synchronisieren und sync-state abrufen")
			return
		}
	}

	if req.Preview {
		d.previewRun(w, r, eeg, start, end, memberIDs, req)
		return
	}

	if !req.Force {
		if p, ok := d.precheckRun(r.Context(), eeg.ID, start, end, req.BillingType, memberIDs); !ok {
			writeProblem(w, r, p)
			return
		}
	}
	apiKey := PrincipalFrom(r.Context()).Key.ID
	var cs *string
	if req.RequireSyncChecksum != "" {
		cs = &req.RequireSyncChecksum
	}
	job := &repository.ServiceBillingJob{EegID: eeg.ID, APIKeyID: &apiKey, PeriodStart: start, PeriodEnd: end, BillingType: req.BillingType,
		MemberIDs: memberIDs, Force: req.Force, AutoFinalize: req.AutoFinalize, SendInvoices: req.SendInvoices, SyncChecksum: cs}
	if err := d.Billing.Jobs.Create(r.Context(), job); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	d.emit(r.Context(), eeg.OrganizationID, eeg.ID, EventRunQueued, runEventData(job, nil))
	v, _ := d.loadRunView(r.Context(), job, nil)
	v.MemberExternalIDs = req.MemberExternalIDs
	w.Header().Set("Location", v.Links.Self)
	writeJSON(w, http.StatusAccepted, v)
}

// precheckRun führt die schnellen Prüfungen synchron aus, damit der Aufrufer sofort eine klare Antwort bekommt
// (die Ausführung prüft sie erneut — zwischen Annahme und Start kann sich etwas ändern).
func (d *Deps) precheckRun(ctx context.Context, eegID uuid.UUID, start, end time.Time, billingType string, memberIDs []uuid.UUID) (Problem, bool) {
	memberStrs := make([]string, len(memberIDs))
	for i, id := range memberIDs {
		memberStrs[i] = id.String()
	}
	if ex, err := d.Billing.Runs.FindOverlap(ctx, eegID, start, end, billingType, memberStrs); err == nil && ex != nil {
		extra := map[string]any{"existing_period_start": ex.PeriodStart.Format("2006-01-02"), "existing_period_end": ex.PeriodEnd.Format("2006-01-02"), "existing_status": ex.Status}
		if j, err := d.Billing.Jobs.GetByRunID(ctx, eegID, ex.ID); err == nil {
			extra["existing_run_id"] = j.ID.String()
		}
		return Problem{Status: http.StatusConflict, Code: CodeOverlap, Title: "Überlappender Abrechnungslauf",
			Detail: "Im Zeitraum existiert bereits ein Lauf gleichen Umfangs (force=true übergeht die Prüfung)", Extra: extra}, false
	} else if err != nil {
		return Problem{Status: 500, Code: CodeInternal, Title: "Interner Fehler"}, false
	}
	if id, err := d.Billing.Jobs.HasInFlightOverlap(ctx, eegID, start, end, billingType, memberIDs); err == nil && id != nil {
		return Problem{Status: http.StatusConflict, Code: CodeOverlap, Title: "Überlappender Abrechnungslauf",
			Detail: "Ein Lauf gleichen Umfangs ist bereits eingereiht oder wird ausgeführt", Extra: map[string]any{"existing_run_id": id.String()}}, false
	} else if err != nil {
		return Problem{Status: 500, Code: CodeInternal, Title: "Interner Fehler"}, false
	}
	gaps, err := d.Master.Readings.MissingIntervalDetails(ctx, eegID, start, end)
	if err != nil {
		return Problem{Status: 500, Code: CodeInternal, Title: "Interner Fehler"}, false
	}
	if len(gaps) > 0 {
		return Problem{Status: http.StatusUnprocessableEntity, Code: CodeDataGaps, Title: "Messdaten unvollständig",
			Detail: fmt.Sprintf("%d Zählpunkt(e) haben fehlende Intervalle (force=true übergeht die Prüfung)", len(gaps)),
			Extra:  map[string]any{"gaps": gaps}}, false
	}
	sums, err := d.Master.Readings.SumByMemberAndPeriod(ctx, eegID, start, end)
	if err != nil {
		return Problem{Status: 500, Code: CodeInternal, Title: "Interner Fehler"}, false
	}
	allowed := map[uuid.UUID]bool{}
	for _, id := range memberIDs {
		allowed[id] = true
	}
	for _, s := range sums {
		if len(allowed) == 0 || allowed[s.MemberID] {
			return Problem{}, true
		}
	}
	return Problem{Status: http.StatusUnprocessableEntity, Code: CodeNoReadings, Title: "Keine Messdaten im Zeitraum",
		Detail: "Es wurde kein Lauf angelegt"}, false
}

// previewRun rechnet ohne Persistenz und ohne PDFs (nur Beträge).
func (d *Deps) previewRun(w http.ResponseWriter, r *http.Request, eeg *domain.EEG, start, end time.Time, memberIDs []uuid.UUID, req BillingRunRequest) {
	if !req.Force {
		if p, ok := d.precheckRun(r.Context(), eeg.ID, start, end, req.BillingType, memberIDs); !ok && p.Code != CodeOverlap {
			writeProblem(w, r, p) // Überlappung verhindert eine Vorschau nicht
			return
		}
	}
	res, err := d.Billing.Svc.RunBilling(r.Context(), eeg.ID, billing.RunOptions{
		PeriodStart: start, PeriodEnd: end, MemberIDs: memberIDs, BillingType: req.BillingType, Force: true, Preview: true, SkipPDF: true,
	})
	if err != nil {
		p := d.problemFromRunError(err)
		if p.Code == CodeInternal {
			slog.Error("service billing preview failed", "eeg_id", eeg.ID, "error", err)
		}
		writeProblem(w, r, p)
		return
	}
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	type previewInvoice struct {
		MemberExternalID string  `json:"member_external_id"`
		DocumentType     string  `json:"document_type"`
		ConsumptionKwh   float64 `json:"consumption_kwh"`
		GenerationKwh    float64 `json:"generation_kwh"`
		NetAmountEur     float64 `json:"net_amount_eur"`
		VatAmountEur     float64 `json:"vat_amount_eur"`
		TotalAmountEur   float64 `json:"total_amount_eur"`
		PeriodStart      string  `json:"period_start"`
		PeriodEnd        string  `json:"period_end"`
	}
	items := make([]previewInvoice, 0, len(res.Invoices))
	var total float64
	for _, inv := range res.Invoices {
		total += inv.TotalAmount
		items = append(items, previewInvoice{MemberExternalID: ext[inv.MemberID], DocumentType: inv.DocumentType,
			ConsumptionKwh: inv.ConsumptionKwh, GenerationKwh: inv.GenerationKwh, NetAmountEur: inv.NetAmount,
			VatAmountEur: inv.VatAmount, TotalAmountEur: inv.TotalAmount,
			PeriodStart: inv.PeriodStart.In(viennaLoc()).Format("2006-01-02"), PeriodEnd: inv.PeriodEnd.In(viennaLoc()).Format("2006-01-02")})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"preview": true, "invoice_count": len(items), "total_amount_eur": total,
		"imbalance_warning": res.ImbalanceWarning, "warnings": res.ExtraMeterWarnings, "invoices": items,
	})
}

func (d *Deps) listBillingRuns(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	page, ok := ParsePage(w, r)
	if !ok {
		return
	}
	var afterT *time.Time
	var afterID *uuid.UUID
	if page.Cursor != nil {
		afterT, afterID = &page.Cursor.T, &page.Cursor.ID
	}
	jobs, err := d.Billing.Jobs.List(r.Context(), eeg.ID, afterT, afterID, page.Limit)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	var next *string
	if len(jobs) > page.Limit {
		jobs = jobs[:page.Limit]
		c := EncodeCursor(Cursor{T: jobs[len(jobs)-1].CreatedAt, ID: jobs[len(jobs)-1].ID})
		next = &c
	}
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	items := make([]runView, 0, len(jobs))
	for i := range jobs {
		v, _ := d.loadRunView(r.Context(), &jobs[i], ext)
		items = append(items, v)
	}
	writeJSON(w, http.StatusOK, Page[runView]{Items: items, NextCursor: next})
}

// runFromRequest lädt Auftrag und (falls vorhanden) Lauf; schreibt 404, wenn die ID nicht zur EEG gehört.
func (d *Deps) runFromRequest(w http.ResponseWriter, r *http.Request, eeg *domain.EEG) (*repository.ServiceBillingJob, *domain.BillingRun, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "runId"))
	if err != nil {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Lauf nicht gefunden")
		return nil, nil, false
	}
	j, err := d.Billing.Jobs.Get(r.Context(), eeg.ID, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Lauf nicht gefunden")
		} else {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		}
		return nil, nil, false
	}
	var run *domain.BillingRun
	if j.BillingRunID != nil {
		run, _ = d.Billing.Runs.GetByID(r.Context(), *j.BillingRunID)
	}
	return j, run, true
}

func (d *Deps) getBillingRun(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	j, _, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return
	}
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	v, _ := d.loadRunView(r.Context(), j, ext)
	writeJSON(w, http.StatusOK, v)
}

func (d *Deps) invalidState(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, r, http.StatusConflict, CodeInvalidState, "Aktion im aktuellen Status nicht möglich", detail)
}

func (d *Deps) finalizeBillingRun(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	j, run, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return
	}
	if run == nil || run.Status != "draft" {
		d.invalidState(w, r, "Nur Läufe im Status draft können finalisiert werden")
		return
	}
	if err := d.Billing.Svc.FinalizeRun(r.Context(), run.ID); err != nil {
		d.invalidState(w, r, err.Error())
		return
	}
	d.emit(r.Context(), eeg.OrganizationID, eeg.ID, EventRunFinalized, runEventData(j, map[string]any{"invoice_count": run.InvoiceCount, "total_amount_eur": run.TotalAmount}))
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	v, _ := d.loadRunView(r.Context(), j, ext)
	writeJSON(w, http.StatusOK, v)
}

func (d *Deps) cancelBillingRun(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	j, run, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return
	}
	if run == nil || run.Status != "finalized" {
		d.invalidState(w, r, "Nur finalisierte Läufe können storniert werden (Entwürfe werden verworfen: DELETE)")
		return
	}
	if err := d.Billing.Svc.CancelRun(r.Context(), eeg, run.ID); err != nil {
		if strings.Contains(err.Error(), "cancel") {
			d.invalidState(w, r, err.Error())
			return
		}
		slog.Error("service billing: cancel failed", "run_id", j.ID, "error", err)
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	v, _ := d.loadRunView(r.Context(), j, ext)
	writeJSON(w, http.StatusOK, v)
}

func (d *Deps) deleteBillingRun(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	j, run, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return
	}
	switch {
	case j.Status == "queued" || j.Status == "running":
		d.invalidState(w, r, "Der Lauf wird noch ausgeführt")
		return
	case j.Status == "failed":
		// kein Lauf entstanden: Auftrag einfach entfernen
	case run == nil || run.Status != "draft":
		d.invalidState(w, r, "Nur Entwürfe (draft) und fehlgeschlagene Aufträge können verworfen werden — finalisierte Läufe über cancel stornieren")
		return
	default:
		if err := d.Billing.Runs.DeleteDraft(r.Context(), run.ID); err != nil {
			d.invalidState(w, r, err.Error()) // z. B. bereits versendete/bezahlte Rechnungen
			return
		}
	}
	if err := d.Billing.Jobs.Delete(r.Context(), eeg.ID, j.ID); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
