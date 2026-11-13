package serviceapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/billing"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	"github.com/lutzerb/eegabrechnung/internal/sepa"
	"github.com/xuri/excelize/v2"
)

// ---- Ausgabe-DTOs (ohne Server-Dateipfade) ----

type sepaReturnView struct {
	ReturnAt string `json:"return_at"`
	Reason   string `json:"reason"`
	Note     string `json:"note"`
}

type invoiceLinks struct {
	Self      string  `json:"self"`
	PDF       string  `json:"pdf"`
	StornoPDF *string `json:"storno_pdf"`
}

type invoiceView struct {
	ID                string          `json:"id"`
	BillingRunID      *string         `json:"billing_run_id"`
	MemberExternalID  string          `json:"member_external_id"`
	DocumentType      string          `json:"document_type"`
	Number            string          `json:"number"`
	NumberSeq         *int            `json:"number_seq"`
	Status            string          `json:"status"`
	PeriodStart       string          `json:"period_start"`
	PeriodEnd         string          `json:"period_end"`
	ConsumptionKwh    float64         `json:"consumption_kwh"`
	GenerationKwh     float64         `json:"generation_kwh"`
	ConsumptionNetEur float64         `json:"consumption_net_eur"`
	ConsumptionVatPct float64         `json:"consumption_vat_pct"`
	ConsumptionVatEur float64         `json:"consumption_vat_eur"`
	GenerationNetEur  float64         `json:"generation_net_eur"`
	GenerationVatPct  float64         `json:"generation_vat_pct"`
	GenerationVatEur  float64         `json:"generation_vat_eur"`
	ReferralBonusEur  float64         `json:"referral_bonus_eur"`
	NetEur            float64         `json:"net_eur"`
	VatEur            float64         `json:"vat_eur"`
	TotalEur          float64         `json:"total_eur"`
	SentAt            *time.Time      `json:"sent_at"`
	PaidAt            *string         `json:"paid_at"`
	SepaReturn        *sepaReturnView `json:"sepa_return"`
	Links             invoiceLinks    `json:"links"`
	Positionen        []lineView      `json:"positionen,omitempty"`
}

type lineView struct {
	Art          string         `json:"art"`
	Beschreibung string         `json:"beschreibung"`
	MengeKwh     *float64       `json:"menge_kwh"`
	Menge        *float64       `json:"menge"`
	Einheit      string         `json:"einheit"`
	Einzelpreis  *float64       `json:"einzelpreis"`
	PreisEinheit string         `json:"preis_einheit"`
	NettoEur     float64        `json:"netto_eur"`
	UstPct       float64        `json:"ust_pct"`
	UstEur       float64        `json:"ust_eur"`
	ZeitraumVon  *string        `json:"zeitraum_von"`
	ZeitraumBis  *string        `json:"zeitraum_bis"`
	Meta         map[string]any `json:"meta,omitempty"`
}

var lineArt = map[string]string{
	"energy_consumption": "bezug", "energy_generation": "einspeisung", "fixed_fee": "fixgebuehr", "participation_fee": "mitgliedsbeitrag",
	"meter_point_fee": "zaehlpunktsgebuehr", "service_fee_consumption": "servicegebuehr_bezug",
	"service_fee_generation": "servicegebuehr_einspeisung", "extra_meter": "zusatzzaehler", "referral_bonus": "werbebonus",
}

func toLineView(l domain.InvoiceLine) lineView {
	v := lineView{Art: lineArt[l.Kind], Beschreibung: l.Description, Einheit: l.Unit, Einzelpreis: l.UnitPrice, PreisEinheit: l.UnitPriceUnit,
		NettoEur: l.NetAmount, UstPct: l.VatPct, UstEur: l.VatAmount, ZeitraumVon: dateStr(l.PeriodFrom), ZeitraumBis: dateStr(l.PeriodTo), Meta: l.Meta}
	if v.Art == "" {
		v.Art = l.Kind
	}
	if l.Unit == "kWh" {
		v.MengeKwh = l.Quantity
	} else {
		v.Menge = l.Quantity
	}
	return v
}

// invoiceLabel formatiert die Dokumentnummer (Rechnung: Rechnungs-, Gutschrift: Gutschrift-Nummernkreis).
func invoiceLabel(eeg *domain.EEG, inv *domain.Invoice) string {
	if inv.InvoiceNumber == nil {
		return inv.ID.String()[:8]
	}
	prefix, digits := eeg.InvoiceNumberPrefix, eeg.InvoiceNumberDigits
	if inv.DocumentType == "credit_note" {
		prefix, digits = eeg.CreditNoteNumberPrefix, eeg.CreditNoteNumberDigits
	}
	if digits <= 0 {
		digits = 4
	}
	return fmt.Sprintf("%s%0*d", prefix, digits, *inv.InvoiceNumber)
}

func toInvoiceView(eeg *domain.EEG, inv domain.Invoice, ext map[uuid.UUID]string, lines []domain.InvoiceLine) invoiceView {
	self := eegBase(eeg.ID) + "/invoices/" + inv.ID.String()
	v := invoiceView{
		ID: inv.ID.String(), MemberExternalID: ext[inv.MemberID], DocumentType: inv.DocumentType, Number: invoiceLabel(eeg, &inv),
		NumberSeq: inv.InvoiceNumber, Status: inv.Status,
		PeriodStart: inv.PeriodStart.In(viennaLoc()).Format("2006-01-02"), PeriodEnd: inv.PeriodEnd.In(viennaLoc()).Format("2006-01-02"),
		ConsumptionKwh: inv.ConsumptionKwh, GenerationKwh: inv.GenerationKwh,
		ConsumptionNetEur: inv.ConsumptionNetAmount, ConsumptionVatPct: inv.ConsumptionVatPct, ConsumptionVatEur: inv.ConsumptionVatAmount,
		GenerationNetEur: inv.GenerationNetAmount, GenerationVatPct: inv.GenerationVatPct, GenerationVatEur: inv.GenerationVatAmount,
		NetEur: inv.NetAmount, VatEur: inv.VatAmount, TotalEur: inv.TotalAmount, SentAt: inv.SentAt, PaidAt: dateStr(inv.PaidAt),
		Links: invoiceLinks{Self: self, PDF: self + "/pdf"},
	}
	if inv.BillingRunID != nil {
		s := inv.BillingRunID.String()
		v.BillingRunID = &s
	}
	if inv.StornoPdfPath != "" {
		s := self + "/pdf?variant=storno"
		v.Links.StornoPDF = &s
	}
	if inv.SepaReturnAt != nil {
		v.SepaReturn = &sepaReturnView{ReturnAt: inv.SepaReturnAt.Format("2006-01-02"), Reason: inv.SepaReturnReason, Note: inv.SepaReturnNote}
	}
	for _, l := range lines {
		if l.Kind == "referral_bonus" {
			v.ReferralBonusEur = -l.NetAmount
		}
		v.Positionen = append(v.Positionen, toLineView(l))
	}
	return v
}

// ---- Listen ----

// runInvoices lädt die Rechnungen eines (EEG-geprüften) Auftrags/Laufs.
func (d *Deps) listRunInvoices(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	_, run, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return
	}
	if run == nil {
		writeJSON(w, http.StatusOK, Page[invoiceView]{Items: []invoiceView{}})
		return
	}
	invs, err := d.Billing.Invoices.ListByBillingRun(r.Context(), run.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	d.pageInvoices(w, r, eeg, invs, false)
}

func (d *Deps) listInvoices(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	invs, err := d.Billing.Invoices.ListByEeg(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	q := r.URL.Query()
	var errs []FieldError
	if s := q.Get("status"); s != "" && !oneOf(s, []string{"draft", "pending", "sent", "paid", "cancelled"}) {
		errs = append(errs, FieldError{Field: "status", Message: "erlaubt: draft, pending, sent, paid, cancelled"})
	}
	from, ferr := optDay(q.Get("period_from"))
	to, terr := optDay(q.Get("period_to"))
	if ferr != nil {
		errs = append(errs, FieldError{Field: "period_from", Message: "Format YYYY-MM-DD"})
	}
	if terr != nil {
		errs = append(errs, FieldError{Field: "period_to", Message: "Format YYYY-MM-DD"})
	}
	var memberID *uuid.UUID
	if ext := q.Get("member_external_id"); ext != "" {
		m, err := d.Master.Members.GetByExternalID(r.Context(), eeg.ID, ext)
		if err != nil {
			errs = append(errs, FieldError{Field: "member_external_id", Message: "Mitglied unbekannt"})
		} else {
			memberID = &m.ID
		}
	}
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	filtered := invs[:0]
	for _, inv := range invs {
		switch {
		case q.Get("status") != "" && inv.Status != q.Get("status"):
		case memberID != nil && inv.MemberID != *memberID:
		case q.Get("sepa_returned") == "true" && inv.SepaReturnAt == nil:
		case from != nil && inv.PeriodStart.Before(*from):
		case to != nil && inv.PeriodEnd.After(to.AddDate(0, 0, 1)):
		default:
			filtered = append(filtered, inv)
		}
	}
	d.pageInvoices(w, r, eeg, filtered, false)
}

func optDay(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, viennaLoc())
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (d *Deps) pageInvoices(w http.ResponseWriter, r *http.Request, eeg *domain.EEG, invs []domain.Invoice, withLines bool) {
	page, ok := ParsePage(w, r)
	if !ok {
		return
	}
	sort.Slice(invs, func(i, j int) bool {
		if !invs[i].CreatedAt.Equal(invs[j].CreatedAt) {
			return invs[i].CreatedAt.Before(invs[j].CreatedAt)
		}
		return invs[i].ID.String() < invs[j].ID.String()
	})
	ext, err := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	var window []domain.Invoice
	var next *string
	for i := range invs {
		inv := invs[i]
		if page.Cursor != nil && (inv.CreatedAt.Before(page.Cursor.T) || (inv.CreatedAt.Equal(page.Cursor.T) && inv.ID.String() <= page.Cursor.ID.String())) {
			continue
		}
		if len(window) == page.Limit {
			last := window[len(window)-1]
			c := EncodeCursor(Cursor{T: last.CreatedAt, ID: last.ID})
			next = &c
			break
		}
		window = append(window, inv)
	}
	ids := make([]uuid.UUID, len(window))
	for i, inv := range window {
		ids[i] = inv.ID
	}
	lines, err := d.Billing.Invoices.ListLinesByInvoices(r.Context(), ids)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	items := make([]invoiceView, 0, len(window))
	for _, inv := range window {
		var ls []domain.InvoiceLine
		if withLines {
			ls = lines[inv.ID]
		}
		items = append(items, toInvoiceView(eeg, inv, ext, ls))
	}
	writeJSON(w, http.StatusOK, Page[invoiceView]{Items: items, NextCursor: next})
}

// invoiceFromRequest lädt eine Rechnung der EEG (fremde/unbekannte ID → 404).
func (d *Deps) invoiceFromRequest(w http.ResponseWriter, r *http.Request, eeg *domain.EEG) (*domain.Invoice, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "invoiceId"))
	if err == nil {
		var inv *domain.Invoice
		if inv, err = d.Billing.Invoices.GetByID(r.Context(), id); err == nil && inv.EegID == eeg.ID {
			return inv, true
		}
	}
	WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Rechnung nicht gefunden")
	return nil, false
}

func (d *Deps) getInvoice(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	inv, ok := d.invoiceFromRequest(w, r, eeg)
	if !ok {
		return
	}
	d.respondInvoice(w, r, eeg, inv, http.StatusOK)
}

func (d *Deps) respondInvoice(w http.ResponseWriter, r *http.Request, eeg *domain.EEG, inv *domain.Invoice, status int) {
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	lines, err := d.Billing.Invoices.ListLinesByInvoices(r.Context(), []uuid.UUID{inv.ID})
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	writeJSON(w, status, toInvoiceView(eeg, *inv, ext, lines[inv.ID]))
}

func (d *Deps) getInvoicePDF(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	inv, ok := d.invoiceFromRequest(w, r, eeg)
	if !ok {
		return
	}
	path, name := inv.PdfPath, invoiceLabel(eeg, inv)+".pdf"
	switch v := r.URL.Query().Get("variant"); v {
	case "", "original":
	case "storno":
		path, name = inv.StornoPdfPath, "Storno-"+name
	default:
		WriteValidation(w, r, []FieldError{{Field: "variant", Message: "erlaubt: original, storno"}})
		return
	}
	data, err := os.ReadFile(path)
	if path == "" || err != nil {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Für dieses Dokument liegt kein PDF vor")
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", sanitizeName(name)))
	_, _ = w.Write(data)
}

func sanitizeName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, s)
}

// ---- Lauf-Exporte ----

// finalizedRun lädt den Lauf und verlangt einen nicht stornierten, nicht mehr nur eingereihten Zustand.
func (d *Deps) runInvoicesForExport(w http.ResponseWriter, r *http.Request, eeg *domain.EEG, needFinalized bool) (*domain.BillingRun, []domain.Invoice, bool) {
	_, run, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return nil, nil, false
	}
	if run == nil {
		d.invalidState(w, r, "Der Lauf hat noch keine Ergebnisse")
		return nil, nil, false
	}
	if needFinalized && run.Status != "finalized" {
		d.invalidState(w, r, "Nur für finalisierte Läufe verfügbar (Status: "+run.Status+")")
		return nil, nil, false
	}
	invs, err := d.Billing.Invoices.ListByBillingRun(r.Context(), run.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return nil, nil, false
	}
	return run, invs, true
}

func (d *Deps) runDocumentsZip(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	run, invs, ok := d.runInvoicesForExport(w, r, eeg, false)
	if !ok {
		return
	}
	members, _ := d.Master.Members.ListByEeg(r.Context(), eeg.ID)
	byID := map[uuid.UUID]domain.Member{}
	for _, m := range members {
		byID[m.ID] = m
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	used := map[string]int{}
	for i := range invs {
		inv := &invs[i]
		data, err := os.ReadFile(inv.PdfPath)
		if inv.PdfPath == "" || err != nil {
			continue
		}
		name := sanitizeName(invoiceLabel(eeg, inv))
		if m, ok := byID[inv.MemberID]; ok {
			n := strings.TrimSpace(m.Name2)
			if n == "" {
				n = strings.TrimSpace(m.Name1)
			}
			if n != "" {
				name += "-" + sanitizeName(n)
			}
		}
		if c := used[name]; c > 0 {
			used[name] = c + 1
			name = fmt.Sprintf("%s_%d", name, c+1)
		} else {
			used[name] = 1
		}
		if f, err := zw.Create(name + ".pdf"); err == nil {
			_, _ = f.Write(data)
		}
	}
	if err := zw.Close(); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"Rechnungen_%s.zip\"", run.ID.String()[:8]))
	_, _ = w.Write(buf.Bytes())
}

func (d *Deps) runExportXLSX(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	run, invs, ok := d.runInvoicesForExport(w, r, eeg, false)
	if !ok {
		return
	}
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	xf := excelize.NewFile()
	sheet := "Abrechnung"
	xf.SetSheetName("Sheet1", sheet)
	headers := []string{"Nummer", "Typ", "Mitglied (external_id)", "Zeitraum von", "Zeitraum bis", "Bezug kWh", "Einspeisung kWh",
		"Netto EUR", "USt EUR", "Brutto EUR", "Status", "Versendet am", "Bezahlt am"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		xf.SetCellValue(sheet, cell, h)
	}
	for row, inv := range invs {
		sent, paid := "", ""
		if inv.SentAt != nil {
			sent = inv.SentAt.In(viennaLoc()).Format("02.01.2006")
		}
		if inv.PaidAt != nil {
			paid = inv.PaidAt.Format("02.01.2006")
		}
		vals := []any{invoiceLabel(eeg, &inv), inv.DocumentType, ext[inv.MemberID], inv.PeriodStart.In(viennaLoc()).Format("02.01.2006"),
			inv.PeriodEnd.In(viennaLoc()).Format("02.01.2006"), inv.ConsumptionKwh, inv.GenerationKwh, inv.NetAmount, inv.VatAmount,
			inv.TotalAmount, inv.Status, sent, paid}
		for col, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(col+1, row+2)
			xf.SetCellValue(sheet, cell, v)
		}
	}
	out, err := xf.WriteToBuffer()
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"Abrechnung_%s.xlsx\"", run.ID.String()[:8]))
	_, _ = w.Write(out.Bytes())
}

// sepaFile erzeugt pain.008 (Lastschrift) bzw. pain.001 (Gutschriften) für die offenen Dokumente eines finalisierten Laufs.
func (d *Deps) sepaFile(direct bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		eeg, ok := d.eegFromRequest(w, r)
		if !ok {
			return
		}
		_, invs, ok := d.runInvoicesForExport(w, r, eeg, true)
		if !ok {
			return
		}
		members, err := d.Master.Members.ListByEeg(r.Context(), eeg.ID)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
			return
		}
		byID := make(map[uuid.UUID]*domain.Member, len(members))
		for i := range members {
			byID[members[i].ID] = &members[i]
		}
		var open []domain.Invoice
		for _, inv := range invs {
			if inv.Status == "pending" || inv.Status == "sent" || inv.Status == "draft" {
				open = append(open, inv)
			}
		}
		skipped := 0
		var xmlBytes []byte
		var genErr error
		if direct {
			var entries []sepa.Pain008Entry
			for i := range open {
				m, ok := byID[open[i].MemberID]
				if !ok {
					continue
				}
				if open[i].TotalAmount >= 0.005 && m.IBAN == "" {
					skipped++
				}
				entries = append(entries, sepa.Pain008Entry{Invoice: &open[i], Member: m})
			}
			xmlBytes, genErr = sepa.GeneratePain008(eeg, entries)
		} else {
			var e1 []sepa.Pain001Entry
			var e8 []sepa.Pain008Entry
			for i := range open {
				m, ok := byID[open[i].MemberID]
				if !ok {
					continue
				}
				e1 = append(e1, sepa.Pain001Entry{Invoice: &open[i], Member: m})
				e8 = append(e8, sepa.Pain008Entry{Invoice: &open[i], Member: m})
			}
			// Ausführung = nächster Werktag nach dem Einzugstermin der Lastschriften, damit das Konto gedeckt ist.
			exec := sepa.NextWorkday(sepa.Pain008CollectionDate(eeg, e8))
			xmlBytes, genErr = sepa.GeneratePain001(eeg, e1, exec)
		}
		if genErr != nil {
			WriteProblem(w, r, http.StatusUnprocessableEntity, CodeInvalidState, "SEPA-Datei nicht erzeugbar", genErr.Error())
			return
		}
		kind := "pain001"
		if direct {
			kind = "pain008"
		}
		w.Header().Set("Content-Type", "application/xml; charset=UTF-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("%s_%s_%s.xml", kind, eeg.GemeinschaftID, time.Now().Format("20060102"))))
		if skipped > 0 {
			w.Header().Set("X-Skipped-Count", fmt.Sprint(skipped))
		}
		_, _ = w.Write(xmlBytes)
	}
}

// ---- Versand ----

var sendGuard sync.Map // runID → struct{}: verhindert parallelen Doppelversand im selben Prozess

func (d *Deps) sendBillingRun(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	j, run, ok := d.runFromRequest(w, r, eeg)
	if !ok {
		return
	}
	if run == nil || run.Status != "finalized" {
		d.invalidState(w, r, "Versand nur für finalisierte Läufe")
		return
	}
	if problem := sendPrecondition(eeg); problem != "" {
		WriteProblem(w, r, http.StatusUnprocessableEntity, CodeValidationFailed, "Versand nicht möglich", problem)
		return
	}
	if _, busy := sendGuard.LoadOrStore(j.ID, struct{}{}); busy {
		WriteProblem(w, r, http.StatusConflict, CodeConflict, "Versand läuft bereits", "")
		return
	}
	go func() {
		defer sendGuard.Delete(j.ID)
		ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
		defer cancel()
		runID := run.ID
		sr, err := d.Billing.Svc.SendAll(ctx, eeg.ID, &runID, "")
		var res jobResult
		if cur, gerr := d.Billing.Jobs.Get(ctx, eeg.ID, j.ID); gerr == nil && len(cur.Result) > 0 {
			_ = json.Unmarshal(cur.Result, &res)
		}
		if err != nil {
			res.Warnings = append(res.Warnings, "Versand fehlgeschlagen: "+err.Error())
		} else {
			res.Send = sr
		}
		b, _ := json.Marshal(res)
		_ = d.Billing.Jobs.UpdateResult(ctx, j.ID, b)
		if err == nil {
			d.emit(ctx, eeg.OrganizationID, eeg.ID, EventRunSent, runEventData(j, map[string]any{"sent": sr.Sent, "queued": sr.Queued, "skipped": sr.Skipped, "failed": sr.Failed}))
		}
	}()
	ext, _ := d.Master.Members.ExternalIDs(r.Context(), eeg.ID)
	v, _ := d.loadRunView(r.Context(), j, ext)
	w.Header().Set("Location", v.Links.Self)
	writeJSON(w, http.StatusAccepted, v)
}

// sendPrecondition prüft, ob die EEG E-Mails versenden darf/kann (leer = ok).
func sendPrecondition(eeg *domain.EEG) string {
	switch {
	case eeg.IsDemo:
		return "Sandbox-EEG: kein E-Mail-Versand"
	case eeg.SMTPHost == "" || !eeg.HasSmtpPassword || eeg.SMTPFrom == "":
		return "Für diese EEG ist kein E-Mail-Versand eingerichtet (SMTP-Zugang fehlt)"
	}
	return ""
}

func (d *Deps) resendInvoice(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	inv, ok := d.invoiceFromRequest(w, r, eeg)
	if !ok {
		return
	}
	if inv.Status == "cancelled" {
		d.invalidState(w, r, "Stornierte Dokumente werden nicht versendet")
		return
	}
	if problem := sendPrecondition(eeg); problem != "" {
		WriteProblem(w, r, http.StatusUnprocessableEntity, CodeValidationFailed, "Versand nicht möglich", problem)
		return
	}
	member, err := d.Master.Members.GetByID(r.Context(), inv.MemberID)
	if err != nil || member.EegID != eeg.ID {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Mitglied nicht gefunden")
		return
	}
	if member.Email == "" {
		WriteProblem(w, r, http.StatusUnprocessableEntity, CodeValidationFailed, "Versand nicht möglich", "Mitglied hat keine E-Mail-Adresse")
		return
	}
	pdf, err := os.ReadFile(inv.PdfPath)
	if inv.PdfPath == "" || err != nil {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Für dieses Dokument liegt kein PDF vor")
		return
	}
	cfg := invoice.SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}
	if err := invoice.SendInvoice(r.Context(), d.Billing.EmailLog, cfg, member, eeg, inv, pdf, eeg.PortalBaseURL); err != nil {
		WriteProblem(w, r, http.StatusBadGateway, CodeInternal, "Versand fehlgeschlagen", "Der Mailserver hat die Nachricht nicht angenommen")
		return
	}
	_ = d.Billing.Invoices.MarkSent(r.Context(), inv.ID)
	d.emit(r.Context(), eeg.OrganizationID, eeg.ID, EventInvoiceSent, invoiceEventData(eeg, inv))
	fresh, _ := d.Billing.Invoices.GetByID(r.Context(), inv.ID)
	if fresh != nil {
		inv = fresh
	}
	d.respondInvoice(w, r, eeg, inv, http.StatusOK)
}

// ---- Zahlungen ----

func (d *Deps) putPayment(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	inv, ok := d.invoiceFromRequest(w, r, eeg)
	if !ok {
		return
	}
	var req struct {
		Paid   *bool  `json:"paid"`
		PaidAt string `json:"paid_at"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	if req.Paid == nil {
		WriteValidation(w, r, []FieldError{{Field: "paid", Message: "erforderlich"}})
		return
	}
	if inv.Status == "cancelled" {
		d.invalidState(w, r, "Stornierte Dokumente können nicht bezahlt werden")
		return
	}
	ctx := r.Context()
	if *req.Paid {
		at := time.Now().In(viennaLoc())
		paidAt := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
		if req.PaidAt != "" {
			t, err := parseDate(req.PaidAt)
			if err != nil {
				WriteValidation(w, r, []FieldError{{Field: "paid_at", Message: "Format YYYY-MM-DD"}})
				return
			}
			paidAt = *t
		}
		if inv.Status == "paid" {
			// idempotent: gleiches Datum = nichts zu tun, sonst Datum berichtigen
			if err := d.Billing.Invoices.ClearPaid(ctx, inv.ID); err != nil {
				WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
				return
			}
		}
		if err := d.Billing.Invoices.SetPaid(ctx, inv.ID, paidAt); err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
			return
		}
	} else if err := d.Billing.Invoices.ClearPaid(ctx, inv.ID); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	fresh, err := d.Billing.Invoices.GetByID(ctx, inv.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	if *req.Paid && fresh.Status == "paid" && inv.Status != "paid" {
		d.emit(ctx, eeg.OrganizationID, eeg.ID, EventInvoicePaid, invoiceEventData(eeg, fresh))
	}
	d.respondInvoice(w, r, eeg, fresh, http.StatusOK)
}

func (d *Deps) putSepaReturn(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	inv, ok := d.invoiceFromRequest(w, r, eeg)
	if !ok {
		return
	}
	var req struct {
		ReturnAt string `json:"return_at"`
		Reason   string `json:"reason"`
		Note     string `json:"note"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	at, err := parseDate(req.ReturnAt)
	if err != nil || at == nil {
		WriteValidation(w, r, []FieldError{{Field: "return_at", Message: "erforderlich, Format YYYY-MM-DD"}})
		return
	}
	if err := d.Billing.Invoices.SetSepaReturn(r.Context(), inv.ID, *at, clean(req.Reason), clean(req.Note)); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	fresh, _ := d.Billing.Invoices.GetByID(r.Context(), inv.ID)
	d.emit(r.Context(), eeg.OrganizationID, eeg.ID, EventInvoiceRet, invoiceEventData(eeg, fresh))
	d.respondInvoice(w, r, eeg, fresh, http.StatusOK)
}

func (d *Deps) deleteSepaReturn(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	inv, ok := d.invoiceFromRequest(w, r, eeg)
	if !ok {
		return
	}
	if err := d.Billing.Invoices.ClearSepaReturn(r.Context(), inv.ID); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	fresh, _ := d.Billing.Invoices.GetByID(r.Context(), inv.ID)
	d.respondInvoice(w, r, eeg, fresh, http.StatusOK)
}

// readUpload liest das Multipart-Feld "file" (max. 16 MB).
func readUpload(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		WriteValidation(w, r, []FieldError{{Field: "file", Message: "multipart/form-data mit Feld file erforderlich (max. 16 MB)"}})
		return nil, false
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		WriteValidation(w, r, []FieldError{{Field: "file", Message: "erforderlich"}})
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		WriteValidation(w, r, []FieldError{{Field: "file", Message: "nicht lesbar"}})
		return nil, false
	}
	return data, true
}

func (d *Deps) postCamt053(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	data, ok := readUpload(w, r)
	if !ok {
		return
	}
	res, err := d.Billing.Svc.ApplyCAMT053(r.Context(), eeg.ID, data)
	if err != nil {
		if errors.Is(err, billing.ErrCamtParse) {
			WriteProblem(w, r, http.StatusUnprocessableEntity, CodeValidationFailed, "Kontoauszug nicht lesbar", "Die Datei ist kein gültiger CAMT.053")
			return
		}
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	d.emitInvoices(r.Context(), eeg, EventInvoicePaid, res.MatchedIDs)
	writeJSON(w, http.StatusOK, res)
}

func (d *Deps) postCamt054(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	data, ok := readUpload(w, r)
	if !ok {
		return
	}
	res, err := d.Billing.Svc.ApplyCAMT054(r.Context(), eeg.ID, data)
	if err != nil {
		if errors.Is(err, billing.ErrCamtParse) {
			WriteProblem(w, r, http.StatusUnprocessableEntity, CodeValidationFailed, "Avis nicht lesbar", "Die Datei ist kein gültiger CAMT.054")
			return
		}
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	d.emitInvoices(r.Context(), eeg, EventInvoiceRet, res.MatchedIDs)
	writeJSON(w, http.StatusOK, res)
}

// invoiceEventData: kleine Nutzlast zu einer Rechnung (IDs, Nummer, Status, Betrag, Link).
func invoiceEventData(eeg *domain.EEG, inv *domain.Invoice) map[string]any {
	data := map[string]any{
		"invoice_id": inv.ID.String(), "number": invoiceLabel(eeg, inv), "document_type": inv.DocumentType, "status": inv.Status,
		"total_eur": inv.TotalAmount, "links": map[string]string{"self": eegBase(eeg.ID) + "/invoices/" + inv.ID.String()},
	}
	if inv.BillingRunID != nil {
		data["billing_run_internal_id"] = inv.BillingRunID.String()
	}
	if inv.PaidAt != nil {
		data["paid_at"] = inv.PaidAt.Format("2006-01-02")
	}
	return data
}

func (d *Deps) emitInvoices(ctx context.Context, eeg *domain.EEG, event string, ids []uuid.UUID) {
	for _, id := range ids {
		if inv, err := d.Billing.Invoices.GetByID(ctx, id); err == nil {
			d.emit(ctx, eeg.OrganizationID, eeg.ID, event, invoiceEventData(eeg, inv))
		}
	}
}

var _ = repository.ErrNotFound
