package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// viennaLoc is used for member join/leave day boundaries: beitritt_datum and
// austritt_datum are Austrian calendar dates, so their days start and end at
// Vienna midnight. tzdata is embedded via the import in scheduler.go, so the
// lookup also works in Alpine containers; UTC is a last-resort fallback only.
var viennaLoc = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		return time.UTC
	}
	return loc
}()

// Config holds configuration for PDF generation.
type Config struct {
	InvoiceDir string // filesystem directory to store PDFs, default "/data/invoices"
}

// Service handles billing aggregation and invoice generation.
type Service struct {
	db                *pgxpool.Pool
	eegRepo           *repository.EEGRepository
	memberRepo        *repository.MemberRepository
	readingRepo       *repository.ReadingRepository
	invoiceRepo       *repository.InvoiceRepository
	billingRunRepo    *repository.BillingRunRepository
	tariffRepo        *repository.TariffRepository
	emailLogRepo      *repository.EmailLogRepository
	meterPointRepo    *repository.MeterPointRepository
	extraMeterRepo    *repository.ExtraMeterRepository
	referralBonusRepo *repository.ReferralBonusRepository
	outboxRepo        *repository.EmailOutboxRepository // optional; nil = no deferred retry
	cfg               Config
}

// SetOutbox enables deferred retry of invoice mails after temporary SMTP errors.
func (s *Service) SetOutbox(r *repository.EmailOutboxRepository) { s.outboxRepo = r }

func NewService(
	db *pgxpool.Pool,
	eegRepo *repository.EEGRepository,
	memberRepo *repository.MemberRepository,
	readingRepo *repository.ReadingRepository,
	invoiceRepo *repository.InvoiceRepository,
	billingRunRepo *repository.BillingRunRepository,
	tariffRepo *repository.TariffRepository,
	emailLogRepo *repository.EmailLogRepository,
	meterPointRepo *repository.MeterPointRepository,
	extraMeterRepo *repository.ExtraMeterRepository,
	referralBonusRepo *repository.ReferralBonusRepository,
	cfg ...Config,
) *Service {
	s := &Service{
		db:                db,
		eegRepo:           eegRepo,
		memberRepo:        memberRepo,
		readingRepo:       readingRepo,
		invoiceRepo:       invoiceRepo,
		billingRunRepo:    billingRunRepo,
		tariffRepo:        tariffRepo,
		emailLogRepo:      emailLogRepo,
		meterPointRepo:    meterPointRepo,
		extraMeterRepo:    extraMeterRepo,
		referralBonusRepo: referralBonusRepo,
	}
	if len(cfg) > 0 {
		s.cfg = cfg[0]
	}
	if s.cfg.InvoiceDir == "" {
		s.cfg.InvoiceDir = "/data/invoices"
	}
	return s
}

// extraMeterAmounts computes billed Zusatzzähler lines for a member's active
// manually-read submeters (never Netzbetreiber/EDA data) within [from, to], priced
// at the same ct/kWh already resolved for the member's normal Bezug (priceCt).
// A meter without a counter reading on or before `from` has no baseline yet — it
// is skipped (nothing billable) and reported back as a non-blocking warning.
func (s *Service) extraMeterAmounts(ctx context.Context, memberID uuid.UUID, from, to time.Time, priceCt float64) (lines []invoice.ExtraMeterLine, total float64, warnings []string) {
	meters, err := s.extraMeterRepo.ListActiveForMember(ctx, memberID)
	if err != nil || len(meters) == 0 {
		return nil, 0, nil
	}
	for _, m := range meters {
		baseline, err := s.extraMeterRepo.LatestReadingOnOrBefore(ctx, m.ID, from)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Zusatzzähler %q: keine Ablesung vor Periodenbeginn — nicht verrechnet", m.Label))
			continue
		}
		endpoint, err := s.extraMeterRepo.LatestReadingOnOrBefore(ctx, m.ID, to)
		if err != nil {
			continue
		}
		deltaKwh := endpoint.CounterValue - baseline.CounterValue
		if deltaKwh <= 0 {
			continue
		}
		amount := deltaKwh * priceCt / 100
		lines = append(lines, invoice.ExtraMeterLine{Label: m.Label, Kwh: deltaKwh, PriceCt: priceCt, Amount: amount})
		total += amount
	}
	return lines, total, warnings
}

// meterPointKwhBreakdown returns per-ZP billed kWh for a member. Consumption ZPs
// carry their raw wh_self; generation ZPs are scaled proportionally so they sum to totalGen.
func (s *Service) meterPointKwhBreakdown(ctx context.Context, memberID uuid.UUID, from, to time.Time, totalCons, totalGen float64) (consMPs, genMPs []invoice.MeterPointKwh) {
	mpSums, err := s.readingRepo.SumByMeterPointForMember(ctx, memberID, from, to)
	if err != nil {
		return nil, nil
	}
	names := map[string]string{}
	for zp, m := range s.meterPointsByZaehlpunkt(ctx, memberID) {
		names[zp] = m.Anlagenname
	}
	var rawConsTotal, rawGenTotal float64
	for _, mp := range mpSums {
		if mp.Direction == "CONSUMPTION" {
			rawConsTotal += mp.RawKwh
		} else {
			rawGenTotal += mp.RawKwh
		}
	}
	for _, mp := range mpSums {
		if mp.Direction == "CONSUMPTION" {
			kwh := mp.RawKwh
			if rawConsTotal > 0 {
				kwh = mp.RawKwh / rawConsTotal * totalCons
			}
			consMPs = append(consMPs, invoice.MeterPointKwh{Zaehlpunkt: mp.Zaehlpunkt, Anlagenname: names[mp.Zaehlpunkt], Kwh: kwh})
		} else {
			kwh := 0.0
			if rawGenTotal > 0 {
				kwh = mp.RawKwh / rawGenTotal * totalGen
			}
			genMPs = append(genMPs, invoice.MeterPointKwh{Zaehlpunkt: mp.Zaehlpunkt, Anlagenname: names[mp.Zaehlpunkt], Kwh: kwh})
		}
	}
	return consMPs, genMPs
}

// meterPointsByZaehlpunkt fetches a member's meter points keyed by Zaehlpunkt,
// used by energyPeriodRows/generationPeriodRows to clamp each row to its
// meter point's actual active window. Returns nil (unclamped fallback) on a
// query error, same fail-soft precedent as those callers.
func (s *Service) meterPointsByZaehlpunkt(ctx context.Context, memberID uuid.UUID) map[string]domain.MeterPoint {
	mps, err := s.meterPointRepo.ListByMember(ctx, memberID)
	if err != nil {
		return nil
	}
	result := make(map[string]domain.MeterPoint, len(mps))
	for _, mp := range mps {
		result[mp.Zaehlpunkt] = mp
	}
	return result
}

// clampRowToRegistration narrows a per-month period row's [von,bis] to the
// meter point's actual active window (registriert_seit/abgemeldet_am). The
// underlying kWh sum already only reflects readings that exist (a Zählpunkt
// registered on 10.4. has no earlier readings to sum), but the row's printed
// dates previously always used the full calendar month regardless — e.g.
// showing "01.04.2026 – 30.04.2026" for a ZP only active from 10.4. onward,
// within a wider Q2 billing run. registriert_seit/abgemeldet_am nil (never
// explicitly set, e.g. legacy meter points predating this tracking) leaves
// that bound unclamped. abgemeldet_am is the first inactive day (exclusive),
// mirroring the convention in reading.go's MissingIntervals. Returns
// ok=false if the clamp collapses the row entirely (callers keep the unclamped month then).
func clampRowToRegistration(von, bis time.Time, mp domain.MeterPoint) (time.Time, time.Time, bool) {
	if mp.RegistriertSeit != nil {
		start := time.Date(mp.RegistriertSeit.Year(), mp.RegistriertSeit.Month(), mp.RegistriertSeit.Day(), 0, 0, 0, 0, von.Location())
		if start.After(von) {
			von = start
		}
	}
	if mp.AbgemeldetAm != nil {
		end := time.Date(mp.AbgemeldetAm.Year(), mp.AbgemeldetAm.Month(), mp.AbgemeldetAm.Day(), 0, 0, 0, 0, bis.Location()).AddDate(0, 0, -1)
		if end.Before(bis) {
			bis = end
		}
	}
	return von, bis, !bis.Before(von)
}

// clampToActiveWindow narrows a per-month row's [von,bis] to the Zählpunkt's real active
// window. The registration history (meter_point_registration_periods) is authoritative: a
// Zählpunkt that was deregistered and registered again inside the billing period has several
// periods, whereas meter_points.registriert_seit only holds the latest registration (which
// would cut off everything before it). The row is narrowed to the span covered by the
// periods overlapping the month. Without history it falls back to the meter point's own
// registriert_seit/abgemeldet_am (clampRowToRegistration). A row only exists because
// readings exist for that month, so if no window overlaps it, the full month is kept
// instead of dropping the row — it is billed either way.
func (s *Service) clampToActiveWindow(ctx context.Context, mpByZP map[string]domain.MeterPoint, cache map[string][]domain.MeterPointRegistrationPeriod, zp string, von, bis time.Time) (time.Time, time.Time) {
	mp, ok := mpByZP[zp]
	if !ok {
		return von, bis
	}
	periods, cached := cache[zp]
	if !cached {
		periods, _ = s.meterPointRepo.ListRegistrationHistory(ctx, mp.EegID, zp)
		cache[zp] = periods
	}
	if len(periods) == 0 {
		if v, b, keep := clampRowToRegistration(von, bis, mp); keep {
			return v, b
		}
		return von, bis
	}
	var first, last time.Time
	found := false
	for _, p := range periods {
		start := time.Date(p.RegistriertSeit.Year(), p.RegistriertSeit.Month(), p.RegistriertSeit.Day(), 0, 0, 0, 0, von.Location())
		if start.Before(von) {
			start = von
		}
		end := bis
		if p.AbgemeldetAm != nil { // first inactive day (exclusive)
			end = time.Date(p.AbgemeldetAm.Year(), p.AbgemeldetAm.Month(), p.AbgemeldetAm.Day(), 0, 0, 0, 0, von.Location()).AddDate(0, 0, -1)
			if end.After(bis) {
				end = bis
			}
		}
		if end.Before(start) {
			continue
		}
		if !found || start.Before(first) {
			first = start
		}
		if !found || end.After(last) {
			last = end
		}
		found = true
	}
	if !found {
		return von, bis
	}
	return first, last
}

// energyPeriodRows builds the Netzbezug/Community-Verbrauch breakdown table data
// for the "individuell" invoice design (see internal/invoice/pdf_theme.go). Only
// called when eeg.InvoiceDesign == "individuell" — it's an extra query the
// standard design doesn't need. Returns nil (table omitted) on a query error, the
// same fail-soft behavior as the chart history fetch above.
func (s *Service) energyPeriodRows(ctx context.Context, memberID uuid.UUID, from, to time.Time) []invoice.EnergyPeriodRow {
	rows, err := s.readingRepo.MonthlyEnergyByMeterPointForMember(ctx, memberID, from, to)
	if err != nil {
		return nil
	}
	mpByZP := s.meterPointsByZaehlpunkt(ctx, memberID)
	periodCache := map[string][]domain.MeterPointRegistrationPeriod{}
	result := make([]invoice.EnergyPeriodRow, 0, len(rows))
	for _, r := range rows {
		monthStart := time.Date(r.Month.Year(), r.Month.Month(), 1, 0, 0, 0, 0, r.Month.Location())
		monthEnd := monthStart.AddDate(0, 1, -1)
		monthStart, monthEnd = s.clampToActiveWindow(ctx, mpByZP, periodCache, r.Zaehlpunkt, monthStart, monthEnd)
		result = append(result, invoice.EnergyPeriodRow{
			Zaehlpunkt:            r.Zaehlpunkt,
			Anlagenname:           mpByZP[r.Zaehlpunkt].Anlagenname,
			ZeitraumVon:           monthStart,
			ZeitraumBis:           monthEnd,
			GesamtverbrauchKwh:    r.WhTotal,
			NetzbezugKwh:          r.WhTotal - r.WhSelf,
			CommunityVerbrauchKwh: r.WhSelf,
		})
	}
	return result
}

// generationPeriodRows builds the Gesamteinspeisung/Abnahme durch Energiegemeinschaft/
// Resteinspeisung breakdown table data for the "individuell" invoice design (see
// internal/invoice/pdf_theme.go) — the generation-side counterpart of
// energyPeriodRows. Only called when eeg.InvoiceDesign == "individuell". Returns
// nil (table omitted) on a query error, same fail-soft behavior as energyPeriodRows.
func (s *Service) generationPeriodRows(ctx context.Context, memberID uuid.UUID, from, to time.Time) []invoice.GenerationPeriodRow {
	rows, err := s.readingRepo.MonthlyGenerationByMeterPointForMember(ctx, memberID, from, to)
	if err != nil {
		return nil
	}
	mpByZP := s.meterPointsByZaehlpunkt(ctx, memberID)
	periodCache := map[string][]domain.MeterPointRegistrationPeriod{}
	result := make([]invoice.GenerationPeriodRow, 0, len(rows))
	for _, r := range rows {
		monthStart := time.Date(r.Month.Year(), r.Month.Month(), 1, 0, 0, 0, 0, r.Month.Location())
		monthEnd := monthStart.AddDate(0, 1, -1)
		monthStart, monthEnd = s.clampToActiveWindow(ctx, mpByZP, periodCache, r.Zaehlpunkt, monthStart, monthEnd)
		result = append(result, invoice.GenerationPeriodRow{
			Zaehlpunkt:           r.Zaehlpunkt,
			Anlagenname:          mpByZP[r.Zaehlpunkt].Anlagenname,
			ZeitraumVon:          monthStart,
			ZeitraumBis:          monthEnd,
			GesamteinspeisungKwh: r.WhTotal,
			AbnahmeKwh:           r.WhCommunity,
			ResteinspeisungKwh:   r.WhTotal - r.WhCommunity,
		})
	}
	return result
}

// chartHistory builds the MonthlyKwh slice for the invoice "Verbrauchsentwicklung"
// chart over [from,to] (used by both RunBilling and RegeneratePDF, previously
// duplicated inline at each call site). MonthlySummaryForMember's ConsumptionKwh/
// GenerationKwh are already the community-covered amounts (wh_self/wh_community —
// same as the invoice's "Bezug Strom"/"Einspeisung Strom" line items), NOT the
// member's physical totals. When includeSplit is true this additionally fetches
// the TOTAL (wh_total) via MonthlyEnergyByMeterPointForMember/
// MonthlyGenerationByMeterPointForMember (already used for the current-period
// energyPeriodRows/generationPeriodRows tables), sums it across the member's
// Zählpunkte per month, and merges it in as TotalConsumptionKwh/TotalGenerationKwh
// — two extra queries, only run when the "individuell" design's percentage chart
// is selected (see drawPercentBarChartThemed), same opt-in/fail-soft precedent as
// energyPeriodRows/generationPeriodRows.
func (s *Service) chartHistory(ctx context.Context, memberID uuid.UUID, from, to time.Time, includeSplit bool) []invoice.MonthlyKwh {
	rawHistory, err := s.readingRepo.MonthlySummaryForMember(ctx, memberID, from, to)
	if err != nil {
		return nil
	}
	result := make([]invoice.MonthlyKwh, 0, len(rawHistory))
	for _, h := range rawHistory {
		result = append(result, invoice.MonthlyKwh{Month: h.Month, ConsumptionKwh: h.ConsumptionKwh, GenerationKwh: h.GenerationKwh})
	}
	if !includeSplit {
		return result
	}
	// Keyed by "YYYY-MM" rather than the raw time.Time — both queries compute
	// month via the identical date_trunc(...) SQL expression so the instants
	// match, but pgx timestamptz decoding isn't a documented map-key-equality
	// guarantee, so a normalized string key sidesteps that entirely.
	totalCons := map[string]float64{}
	if rows, err := s.readingRepo.MonthlyEnergyByMeterPointForMember(ctx, memberID, from, to); err == nil {
		for _, r := range rows {
			totalCons[r.Month.Format("2006-01")] += r.WhTotal
		}
	}
	totalGen := map[string]float64{}
	if rows, err := s.readingRepo.MonthlyGenerationByMeterPointForMember(ctx, memberID, from, to); err == nil {
		for _, r := range rows {
			totalGen[r.Month.Format("2006-01")] += r.WhTotal
		}
	}
	for i := range result {
		key := result[i].Month.Format("2006-01")
		result[i].TotalConsumptionKwh = totalCons[key]
		result[i].TotalGenerationKwh = totalGen[key]
	}
	return result
}

// SendAllResult holds the outcome of a bulk email send.
type SendAllResult struct {
	Sent    int      `json:"sent"`
	Queued  int      `json:"queued"`  // temporary SMTP error (e.g. provider limit) — retried automatically later
	Skipped int      `json:"skipped"` // no email address or no PDF
	Failed  int      `json:"failed"`
	Errors  []string `json:"errors,omitempty"`
}

// SendAll sends all unsent (draft/pending) invoices for the given EEG
// (optionally scoped to a billing run) to members who have an email address and a generated PDF.
func (s *Service) SendAll(ctx context.Context, eegID uuid.UUID, billingRunID *uuid.UUID, note string) (*SendAllResult, error) {
	eeg, err := s.eegRepo.GetByIDInternal(ctx, eegID)
	if err != nil {
		return nil, fmt.Errorf("get eeg: %w", err)
	}

	var invoices []domain.Invoice
	if billingRunID != nil {
		invoices, err = s.invoiceRepo.ListByBillingRun(ctx, *billingRunID)
	} else {
		invoices, err = s.invoiceRepo.ListByEeg(ctx, eegID)
	}
	if err != nil {
		return nil, fmt.Errorf("list invoices: %w", err)
	}

	result := &SendAllResult{}

	// Invoices already waiting in the outbox must not be queued/sent a second time.
	queuedInv := map[uuid.UUID]bool{}
	if s.outboxRepo != nil {
		if m, err := s.outboxRepo.PendingInvoiceIDs(ctx, eegID); err == nil {
			queuedInv = m
		}
	}
	deferAll := false // set after the first temporary error: queue the rest without hammering the server

	smtpCfg := invoice.SMTPConfig{
		Host:     eeg.SMTPHost,
		From:     eeg.SMTPFrom,
		Username: eeg.SMTPUser,
		Password: eeg.SMTPPassword,
	}

	// The SMTP connection is opened lazily on the first message that actually
	// needs sending, and reused for every subsequent one in this run — avoids
	// paying connect+TLS+auth per invoice (net/smtp.SendMail does that per call).
	var bulkSender *invoice.BulkSender
	defer func() {
		if bulkSender != nil {
			bulkSender.Close()
		}
	}()

	for i := range invoices {
		inv := &invoices[i]
		// Only send draft or pending invoices
		if inv.Status != "draft" && inv.Status != "pending" {
			continue
		}
		if inv.PdfPath == "" {
			result.Skipped++
			continue
		}
		if queuedInv[inv.ID] {
			result.Queued++
			continue
		}

		member, err := s.memberRepo.GetByID(ctx, inv.MemberID)
		if err != nil {
			result.Skipped++
			continue
		}
		if member.Email == "" {
			result.Skipped++
			continue
		}

		pdfData, err := os.ReadFile(inv.PdfPath)
		if err != nil {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("invoice %s: PDF not readable: %v", inv.ID, err))
			continue
		}

		invID := inv.ID
		memID := member.ID
		msgBytes, buildErr := invoice.BuildInvoiceMessage(mailutil.FormatAddress(eeg.DisplayNameOrName(), smtpCfg.From), member.Email, inv, eeg, member, pdfData, eeg.PortalBaseURL, note)
		if buildErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("invoice %s (%s): build message: %v", inv.ID, member.Email, buildErr))
			continue
		}
		subject := invoice.InvoiceSubject(inv, eeg, member)
		entry := domain.EmailLogEntry{
			EegID:     eeg.ID,
			EmailType: "invoice",
			ToAddress: member.Email,
			Subject:   subject,
			MemberID:  &memID,
			InvoiceID: &invID,
		}

		// queue defers the message to the outbox (retried automatically with backoff).
		queue := func(cause string) bool {
			if s.outboxRepo == nil {
				return false
			}
			qerr := s.outboxRepo.Enqueue(ctx, repository.OutboxItem{
				EegID: eeg.ID, EmailType: "invoice", ToAddress: member.Email, Subject: subject,
				MemberID: &memID, InvoiceID: &invID, Msg: msgBytes,
			}, cause, time.Now().Add(repository.Backoff(1)))
			if qerr != nil {
				slog.Warn("failed to queue invoice mail", "invoice_id", inv.ID, "error", qerr)
				return false
			}
			result.Queued++
			return true
		}

		if deferAll {
			if queue("") {
				continue
			}
		}

		if bulkSender == nil {
			bulkSender, err = invoice.NewBulkSender(smtpCfg)
			if err != nil {
				if invoice.IsRetryableSendError(err) {
					deferAll = true
					if queue(err.Error()) {
						continue
					}
				}
				result.Failed++
				result.Errors = append(result.Errors, fmt.Sprintf("invoice %s (%s): smtp connect: %v", inv.ID, member.Email, err))
				slog.Warn("failed to open smtp connection", "invoice_id", inv.ID, "email", member.Email, "error", err)
				entry.Status = "failed"
				entry.ErrorMsg = err.Error()
				s.emailLogRepo.Log(ctx, entry)
				continue
			}
		}

		if bulkSender.Dead() {
			deferAll = true
			if queue("smtp connection unavailable") {
				continue
			}
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("invoice %s (%s): smtp connection unavailable", inv.ID, member.Email))
			entry.Status = "failed"
			entry.ErrorMsg = "smtp connection unavailable"
			s.emailLogRepo.Log(ctx, entry)
			continue
		}

		if err := bulkSender.Send(member.Email, msgBytes); err != nil {
			if invoice.IsRetryableSendError(err) {
				deferAll = true
				if queue(err.Error()) {
					slog.Warn("invoice mail queued after temporary error", "invoice_id", inv.ID, "email", member.Email, "error", err)
					continue
				}
			}
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("invoice %s (%s): %v", inv.ID, member.Email, err))
			slog.Warn("failed to send invoice", "invoice_id", inv.ID, "email", member.Email, "error", err)
			entry.Status = "failed"
			entry.ErrorMsg = err.Error()
			s.emailLogRepo.Log(ctx, entry)
			continue
		}
		entry.Status = "sent"
		s.emailLogRepo.Log(ctx, entry)

		if err := s.invoiceRepo.MarkSent(ctx, inv.ID); err != nil {
			slog.Warn("failed to mark invoice as sent", "invoice_id", inv.ID, "error", err)
		}
		result.Sent++
		slog.Info("invoice sent", "invoice_id", inv.ID, "member_id", member.ID, "email", member.Email)
	}

	return result, nil
}

// RunOptions configures a billing run.
type RunOptions struct {
	PeriodStart time.Time
	PeriodEnd   time.Time
	// MemberIDs limits billing to specific members (nil/empty = all members).
	MemberIDs []uuid.UUID
	// BillingType: "all" (default), "consumption_only", "production_only"
	BillingType string
	// Force skips the duplicate-period overlap check.
	Force bool
	// Preview: if true, compute amounts and generate PDFs but do not persist
	// any billing_run or invoice records — nothing is locked or committed.
	Preview bool
	// SkipPDF: only together with Preview — compute the amounts
	// but skip chart history and PDF rendering. Used by the member portal's
	// "bisher offener Betrag", which needs the figures only.
	SkipPDF bool
}

// OverlapError is returned when the requested period overlaps an existing billing run.
type OverlapError struct {
	Existing *domain.BillingRun
}

func (e *OverlapError) Error() string {
	return fmt.Sprintf("period overlaps with existing billing run %s (%s – %s)",
		e.Existing.ID,
		e.Existing.PeriodStart.Format("2006-01-02"),
		e.Existing.PeriodEnd.Format("2006-01-02"),
	)
}

// DataGapError is returned when one or more active meter points are missing
// 15-minute L1/L2 readings within the billing period.
type DataGapError struct {
	Details []repository.MeterPointGapDetail
}

func (e *DataGapError) Error() string {
	return fmt.Sprintf("incomplete data: %d Zählpunkt(e) haben fehlende L1/L2-Intervalle", len(e.Details))
}

// ErrNoReadings is returned when the billing period contains no readings for
// any (selected) member — no billing run is created in that case, so an empty
// run cannot block the period for later attempts.
var ErrNoReadings = errors.New("keine Messdaten im Abrechnungszeitraum")

// ImbalanceWarning is a non-blocking signal that the EEG-wide sums of consumption
// (wh_self) and generation (wh_community) — the same physically shared energy pool,
// reported twice by the Netzbetreiber — diverge by more than the configured
// tolerance. Usually indicates missing readings for a meter point or an allocation
// problem, rather than a billing error, so it never blocks the run.
type ImbalanceWarning struct {
	ConsumptionKwh    float64 `json:"consumption_kwh"`
	GenerationKwh     float64 `json:"generation_kwh"`
	DiffPromille      float64 `json:"diff_promille"`
	ThresholdPromille float64 `json:"threshold_promille"`
}

// RunResult holds the outcome of a billing run.
type RunResult struct {
	BillingRun         *domain.BillingRun `json:"billing_run"`
	Invoices           []domain.Invoice   `json:"invoices"`
	ImbalanceWarning   *ImbalanceWarning  `json:"imbalance_warning,omitempty"`
	ExtraMeterWarnings []string           `json:"extra_meter_warnings,omitempty"`
}

// RunBilling aggregates energy readings for the period and creates invoices.
// Consumption (Bezug) and generation (Einspeisung) are calculated separately;
// the invoice total_amount is the net saldo (Bezug minus Einspeisung credit).
// When opts.Preview is true, all computation and PDF generation happens but
// nothing is persisted — billing_run and invoices are returned in-memory only.
func (s *Service) RunBilling(ctx context.Context, eegID uuid.UUID, opts RunOptions) (result *RunResult, err error) {
	periodStart, periodEnd := opts.PeriodStart, opts.PeriodEnd
	if periodEnd.Before(periodStart) {
		return nil, fmt.Errorf("period_end must be after period_start")
	}

	// Normalize the run scope: anything but the two known filters means "all".
	billingType := opts.BillingType
	if billingType != "consumption_only" && billingType != "production_only" {
		billingType = "all"
	}
	memberIDStrs := make([]string, 0, len(opts.MemberIDs))
	for _, id := range opts.MemberIDs {
		memberIDStrs = append(memberIDStrs, id.String())
	}

	// Overlap check — skipped for preview runs and force-mode.
	// Scope-aware: only runs whose billing_type and member set intersect the
	// requested ones count as a conflict (complementary consumption/production
	// runs or disjoint member subsets over the same period are allowed).
	if !opts.Force && !opts.Preview {
		existing, err := s.billingRunRepo.FindOverlap(ctx, eegID, periodStart, periodEnd, billingType, memberIDStrs)
		if err != nil {
			return nil, fmt.Errorf("overlap check: %w", err)
		}
		if existing != nil {
			return nil, &OverlapError{Existing: existing}
		}

		// Data completeness check: every active ZP must have L1/L2 data for every 15-min slot
		details, err := s.readingRepo.MissingIntervalDetails(ctx, eegID, periodStart, periodEnd)
		if err != nil {
			return nil, fmt.Errorf("completeness check: %w", err)
		}
		if len(details) > 0 {
			return nil, &DataGapError{Details: details}
		}
	}

	eeg, err := s.eegRepo.GetByIDInternal(ctx, eegID)
	if err != nil {
		return nil, fmt.Errorf("get eeg: %w", err)
	}

	// Load the EEG's active tariff plans: the Standardtarif, other parallel EEG-wide plans
	// (assigned to members), and member-specific Individualtarife. Resolved per member below.
	tariffs, err := s.tariffRepo.LoadBillingTariffs(ctx, eegID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("get active tariff: %w", err)
	}
	if defaultTariff := tariffs.Default; defaultTariff != nil {
		slog.Info("using active tariff for billing",
			"schedule_id", defaultTariff.ID,
			"schedule_name", defaultTariff.Name,
			"granularity", defaultTariff.Granularity,
			"entry_count", defaultTariff.EntryCount,
		)
	}
	if len(tariffs.Assignment) > 0 {
		slog.Info("members assigned to parallel tariff plans", "count", len(tariffs.Assignment))
	}
	if len(tariffs.Individual) > 0 {
		slog.Info("using member-specific Individualtarif schedules", "count", len(tariffs.Individual))
	}

	slog.Info("running billing",
		"eeg_id", eegID,
		"gemeinschaft_id", eeg.GemeinschaftID,
		"period_start", periodStart,
		"period_end", periodEnd,
		"energy_price", eeg.EnergyPrice,
		"producer_price", eeg.ProducerPrice,
		"use_vat", eeg.UseVat,
		"billing_type", opts.BillingType,
		"member_filter_count", len(opts.MemberIDs),
		"force", opts.Force,
	)

	// Get per-member energy sums split by direction (CONSUMPTION vs GENERATION)
	sums, err := s.readingRepo.SumByMemberAndPeriod(ctx, eegID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("sum by member: %w", err)
	}

	// Filter by member IDs if specified
	if len(opts.MemberIDs) > 0 {
		allowed := make(map[uuid.UUID]bool, len(opts.MemberIDs))
		for _, id := range opts.MemberIDs {
			allowed[id] = true
		}
		filtered := sums[:0]
		for _, s := range sums {
			if allowed[s.MemberID] {
				filtered = append(filtered, s)
			}
		}
		sums = filtered
	}

	// Refuse to create a run when there is nothing to bill — a persisted empty
	// run would block the period as an overlap for every later attempt.
	if len(sums) == 0 {
		slog.Warn("no readings found for billing period",
			"eeg_id", eegID,
			"period_start", periodStart,
			"period_end", periodEnd,
		)
		return nil, ErrNoReadings
	}

	// EEG-wide generation/consumption balance check — only meaningful for a full,
	// unfiltered run: wh_self (consumption) and wh_community (generation) are the
	// same physically shared energy pool reported twice by the Netzbetreiber, so
	// over the whole community they should match within a small tolerance. A
	// member filter or a consumption/production-only run intentionally looks at
	// only one side and would produce a false positive here.
	var imbalanceWarning *ImbalanceWarning
	if len(opts.MemberIDs) == 0 && billingType == "all" {
		var totalCons, totalGen float64
		for _, sum := range sums {
			totalCons += sum.ConsumptionKwh
			totalGen += sum.GenerationKwh
		}
		if larger := math.Max(totalCons, totalGen); larger > 0 {
			diffPromille := math.Abs(totalCons-totalGen) / larger * 1000
			threshold := eeg.EnergyImbalanceThresholdPromille
			if threshold <= 0 {
				threshold = 1
			}
			if diffPromille > threshold {
				imbalanceWarning = &ImbalanceWarning{
					ConsumptionKwh:    totalCons,
					GenerationKwh:     totalGen,
					DiffPromille:      diffPromille,
					ThresholdPromille: threshold,
				}
				slog.Warn("generation/consumption imbalance exceeds threshold",
					"eeg_id", eegID,
					"consumption_kwh", totalCons,
					"generation_kwh", totalGen,
					"diff_promille", diffPromille,
					"threshold_promille", threshold,
				)
			}
		}
	}

	// Create billing run record before processing invoices (skipped in preview mode)
	run := &domain.BillingRun{
		EegID:       eegID,
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
		Status:      "draft",
		BillingType: billingType,
		MemberIDs:   memberIDStrs,
	}
	if !opts.Preview {
		if err := s.billingRunRepo.Create(ctx, run); err != nil {
			return nil, fmt.Errorf("create billing run: %w", err)
		}
		slog.Info("billing run created", "billing_run_id", run.ID)
		// A run that fails half-way (timeout, canceled request, PDF/DB error) must not stay behind as a
		// partially filled draft: it would block the period as an overlap and bill only some members.
		defer func() {
			if err != nil {
				if delErr := s.billingRunRepo.DeleteDraft(context.WithoutCancel(ctx), run.ID); delErr != nil {
					slog.Error("failed to remove incomplete billing run", "billing_run_id", run.ID, "error", delErr)
				} else {
					slog.Warn("removed incomplete billing run after error", "billing_run_id", run.ID, "error", err)
				}
			}
		}()
	} else {
		slog.Info("preview billing run (not persisted)", "eeg_id", eegID, "period_start", periodStart, "period_end", periodEnd)
	}

	var invoices []domain.Invoice
	var extraMeterWarnings []string
	for _, sum := range sums {
		consumptionKwh := sum.ConsumptionKwh
		generationKwh := sum.GenerationKwh

		// A billing-type-scoped run only concerns members who actually have
		// meter points of that direction. Without this, a pure producer (no
		// consumption meter points at all) still received an invoice on a
		// consumption_only run — generationKwh got zeroed below but the fixed
		// fees (meter/participation/Zählpunktsgebühr) were charged anyway,
		// billing them for Bezug they don't have. Same issue in reverse for
		// production_only and pure consumers.
		switch opts.BillingType {
		case "consumption_only":
			if consumptionKwh == 0 {
				continue
			}
		case "production_only":
			if generationKwh == 0 {
				continue
			}
		}

		// Fetch member early — needed for effective period and credit-note VAT
		member, memberErr := s.memberRepo.GetByID(ctx, sum.MemberID)

		// ── Tariff resolution ────────────────────────────────────────────────────────
		// Individualtarif > assigned EEG-wide plan > Standardtarif. Energy pricing
		// (priceTariff) falls back along the first level with own entries → flat EEG prices;
		// fee overrides cascade per field (nil = EEG value).
		resolved := tariffs.Resolve(sum.MemberID)
		priceTariff := resolved.PriceTariff
		freeKwh, discountPct := eeg.FreeKwh, eeg.DiscountPct
		meterFee, participationFee, zpGebuehr := eeg.MeterFeeEur, eeg.ParticipationFeeEur, eeg.ZaehlpunktsGebuehrEur
		serviceFeeBezugRate, serviceFeeEinspeisungRate := eeg.ServicegebuehrBezugCtKwh, eeg.ServicegebuehrEinspeisungCtKwh
		if v := resolved.FreeKwh; v != nil {
			freeKwh = *v
		}
		if v := resolved.DiscountPct; v != nil {
			discountPct = *v
		}
		if v := resolved.MeterFeeEur; v != nil {
			meterFee = *v
		}
		if v := resolved.ParticipationFeeEur; v != nil {
			participationFee = *v
		}
		if v := resolved.ZaehlpunktsGebuehrEur; v != nil {
			zpGebuehr = *v
		}
		if v := resolved.ServicegebuehrBezugCtKwh; v != nil {
			serviceFeeBezugRate = *v
		}
		if v := resolved.ServicegebuehrEinspeisung; v != nil {
			serviceFeeEinspeisungRate = *v
		}
		activeZPCount, _ := s.meterPointRepo.CountActiveByMember(ctx, sum.MemberID)

		// ── Effective billing period per member ────────────────────────────────
		// Clamp to beitritt_datum / austritt_datum when they fall within the period.
		effectiveStart := periodStart
		effectiveEnd := periodEnd
		if memberErr == nil {
			// An INACTIVE member without an austritt_datum (legacy data — the status
			// column predates the date columns) must not be billed: there is no date
			// to clamp against, and INACTIVE means they left the EEG.
			if member.Status == "INACTIVE" && member.AustrittsDatum == nil {
				slog.Info("skipping INACTIVE member without austritt_datum",
					"member_id", sum.MemberID)
				continue
			}
			// beitritt_datum/austritt_datum are Austrian calendar dates: their day
			// boundaries are Vienna midnights, not UTC midnights (pgx loads the bare
			// date as midnight UTC — using that directly would shift the boundary by
			// 1-2 hours against the reading timestamps).
			if member.BeitrittsDatum != nil {
				bd := member.BeitrittsDatum.UTC()
				bdStart := time.Date(bd.Year(), bd.Month(), bd.Day(), 0, 0, 0, 0, viennaLoc)
				if bdStart.After(periodEnd) {
					// Joined only after the billing period — nothing to bill.
					slog.Info("skipping member — beitritt_datum after billing period",
						"member_id", sum.MemberID, "beitritts_datum", bdStart)
					continue
				}
				if bdStart.After(periodStart) {
					effectiveStart = bdStart
				}
			}
			if member.AustrittsDatum != nil {
				// Treat austritt_datum as end-of-day (Vienna) so the last day is fully billed.
				ad := member.AustrittsDatum.UTC()
				adEndOfDay := time.Date(ad.Year(), ad.Month(), ad.Day(), 23, 59, 59, 0, viennaLoc)
				if !adEndOfDay.After(periodStart) {
					// Left before the billing period — previously such members were
					// billed in full because the clamp never applied.
					slog.Info("skipping member — austritt_datum before billing period",
						"member_id", sum.MemberID, "austritts_datum", adEndOfDay)
					continue
				}
				if adEndOfDay.Before(periodEnd) {
					effectiveEnd = adEndOfDay
				}
			}
			if !effectiveStart.Before(effectiveEnd) {
				slog.Info("skipping member — not in EEG during billing period",
					"member_id", sum.MemberID,
					"effective_start", effectiveStart,
					"effective_end", effectiveEnd,
				)
				continue
			}
			// If the period was clamped, re-query energy sums for the effective window.
			if effectiveStart != periodStart || effectiveEnd != periodEnd {
				if ms, err := s.readingRepo.SumForMember(ctx, eegID, sum.MemberID, effectiveStart, effectiveEnd); err == nil {
					consumptionKwh = ms.ConsumptionKwh
					generationKwh = ms.GenerationKwh
				}
			}
		}

		// ── Fixed fees × months ────────────────────────────────────────────────
		// fee_billing_mode per_month (default): meter/participation fee and
		// Zählpunktsgebühr are charged once per started calendar month (Vienna) of
		// the member's effective billing period — a quarterly run bills 3 months.
		// per_invoice: charged exactly once per billing run (legacy behavior).
		feeMonths := 1
		if eeg.FeeBillingMode == "per_month" {
			feeMonths = calendarMonthsSpanned(effectiveStart, effectiveEnd)
		}
		meterFeeTotal := meterFee * float64(feeMonths)
		participationFeeTotal := participationFee * float64(feeMonths)
		zpGebuehrTotal := float64(activeZPCount) * zpGebuehr * float64(feeMonths)

		// Apply billing type filter
		switch opts.BillingType {
		case "consumption_only":
			generationKwh = 0
		case "production_only":
			consumptionKwh = 0
		}

		// ── Servicegebühr pro kWh (optional, own invoice line) ──────────────────
		// Charged on the full billed kWh (not reduced by free_kwh/discount — same
		// basis generationCredit uses for generationKwh). Both totals are folded
		// into consumptionNet below (not generationCredit) so the Einspeisung fee
		// also gets the EEG-level consumption VAT instead of the member-specific
		// generation VAT, while still reducing the member's net payout by the same
		// amount as a direct deduction from the feed-in credit would.
		serviceFeeBezugTotal := consumptionKwh * serviceFeeBezugRate / 100
		serviceFeeEinspeisungTotal := generationKwh * serviceFeeEinspeisungRate / 100

		// ── Consumption charge (Bezug) ─────────────────────────────────────────
		// Apply free kWh and discount to consumption (Individualtarif-aware)
		effectiveConsumption := math.Max(0, consumptionKwh-freeKwh)
		effectiveConsumption = effectiveConsumption * (1 - discountPct/100)

		// ── Pricing: true time-of-use when a tariff schedule is active ─────────
		// Every 15-min reading is priced with the tariff entry covering its own
		// timestamp (SumTOUForMember). kWh outside every entry use the flat EEG
		// fallback prices. Free kWh and discount scale the consumption amount
		// proportionally across all windows. energyPriceCt/producerPriceCt become
		// the derived consumption-weighted average prices (used for display and
		// the monthly line-item fallback below).
		energyPriceCt, producerPriceCt := eeg.EnergyPrice, eeg.ProducerPrice
		var energyOnlyNet, generationCredit float64
		usedTOU := false
		if priceTariff != nil && len(priceTariff.Entries) > 0 {
			// effectiveEnd is inclusive (…23:59:59) while the TOU query is half-open — +1s aligns both.
			tou, touErr := s.readingRepo.SumTOUForMember(ctx, priceTariff.ID, sum.MemberID, effectiveStart, effectiveEnd.Add(time.Second))
			if touErr == nil {
				usedTOU = true
				rawConsEur := tou.ConsumptionEur
				if unc := consumptionKwh - tou.CoveredConsumptionKwh; unc > 0 {
					rawConsEur += unc * eeg.EnergyPrice / 100
				}
				rawGenEur := tou.GenerationEur
				if unc := generationKwh - tou.CoveredGenerationKwh; unc > 0 {
					rawGenEur += unc * eeg.ProducerPrice / 100
				}
				factor := 0.0
				if consumptionKwh > 0 {
					factor = effectiveConsumption / consumptionKwh
				}
				energyOnlyNet = rawConsEur * factor
				if generationKwh > 0 { // stays 0 when the billing-type filter zeroed generation
					generationCredit = rawGenEur
				}
				if effectiveConsumption > 0 {
					energyPriceCt = energyOnlyNet / effectiveConsumption * 100
				}
				if generationKwh > 0 {
					producerPriceCt = generationCredit / generationKwh * 100
				}
			} else {
				slog.Warn("time-of-use pricing failed — falling back to time-weighted average price",
					"member_id", sum.MemberID, "schedule_id", priceTariff.ID, "error", touErr)
				energyPriceCt, producerPriceCt = tariffWeightedPrice(
					priceTariff.Entries, effectiveStart, effectiveEnd, eeg.EnergyPrice, eeg.ProducerPrice,
				)
			}
		}
		if !usedTOU {
			// Flat pricing (no active tariff) or TOU query failure:
			// ct/kWh ÷ 100 = EUR/kWh — energy-only, excludes all fixed fees
			energyOnlyNet = effectiveConsumption * energyPriceCt / 100
			generationCredit = generationKwh * producerPriceCt / 100
		}
		// ── Zusatzzähler (manually-read submeters) ──────────────────────────────
		// Feature toggle (default off) + consumption-type only — skipped for
		// production_only runs, same as consumptionKwh above.
		var extraMeterLines []invoice.ExtraMeterLine
		var extraMeterTotal float64
		if eeg.ExtraMetersEnabled && opts.BillingType != "production_only" {
			var extraWarnings []string
			extraMeterLines, extraMeterTotal, extraWarnings = s.extraMeterAmounts(ctx, sum.MemberID, effectiveStart, effectiveEnd, energyPriceCt)
			extraMeterWarnings = append(extraMeterWarnings, extraWarnings...)
		}

		// Add fixed fees (meter/participation fee + Zählpunktsgebühr × active meter points, each × feeMonths)
		// and the per-kWh Servicegebühr (Bezug + Einspeisung, see above).
		consumptionNet := energyOnlyNet + meterFeeTotal + participationFeeTotal + zpGebuehrTotal + extraMeterTotal + serviceFeeBezugTotal + serviceFeeEinspeisungTotal

		// ── Net saldo ──────────────────────────────────────────────────────────
		// Net = consumption charge − generation credit
		// Negative → member is owed money (heavy producer)
		netAmount := consumptionNet - generationCredit

		// ── Monthly breakdown for multi-month invoices ─────────────────────────
		// ── Monthly breakdown for multi-month invoices ─────────────────────────
		// Build per-month line items with individual tariff prices.
		// kWh are scaled so months sum to the billed totals.
		// When a tariff schedule is active, each month gets its own weighted price
		// and the billing amounts (consumptionNet, generationCredit) are recomputed
		// from the per-month totals — more accurate than the period-level average.
		monthlyRaw, _ := s.readingRepo.MonthlySummaryForMember(ctx, sum.MemberID, effectiveStart, effectiveEnd)
		var monthlyItems []invoice.MonthlyKwh
		if len(monthlyRaw) > 0 {
			var totalMonthlyC, totalMonthlyG float64
			for _, m := range monthlyRaw {
				totalMonthlyC += m.ConsumptionKwh
				totalMonthlyG += m.GenerationKwh
			}
			for _, m := range monthlyRaw {
				// Per-month price window: Vienna calendar month (MonthlySummaryForMember
				// groups by Vienna months), clamped to the effective period. Half-open
				// [monthStart, monthEnd) — effectiveEnd is inclusive, hence the +1s.
				monthStart := time.Date(m.Month.Year(), m.Month.Month(), 1, 0, 0, 0, 0, viennaLoc)
				monthEnd := monthStart.AddDate(0, 1, 0) // exclusive upper bound for this month
				if monthStart.Before(effectiveStart) {
					monthStart = effectiveStart
				}
				if exclEnd := effectiveEnd.Add(time.Second); monthEnd.After(exclEnd) {
					monthEnd = exclEnd
				}
				mEnergyPriceCt, mProducerPriceCt := eeg.EnergyPrice, eeg.ProducerPrice
				if usedTOU {
					// True time-of-use per month: derive the month's average price from
					// the TOU-priced amount over the month's own readings.
					if tou, touErr := s.readingRepo.SumTOUForMember(ctx, priceTariff.ID, sum.MemberID, monthStart, monthEnd); touErr == nil {
						consEur := tou.ConsumptionEur
						if unc := m.ConsumptionKwh - tou.CoveredConsumptionKwh; unc > 0 {
							consEur += unc * eeg.EnergyPrice / 100
						}
						genEur := tou.GenerationEur
						if unc := m.GenerationKwh - tou.CoveredGenerationKwh; unc > 0 {
							genEur += unc * eeg.ProducerPrice / 100
						}
						if m.ConsumptionKwh > 0 {
							mEnergyPriceCt = consEur / m.ConsumptionKwh * 100
						}
						if m.GenerationKwh > 0 {
							mProducerPriceCt = genEur / m.GenerationKwh * 100
						}
					}
				} else if priceTariff != nil && len(priceTariff.Entries) > 0 {
					mEnergyPriceCt, mProducerPriceCt = tariffWeightedPrice(
						priceTariff.Entries, monthStart, monthEnd, eeg.EnergyPrice, eeg.ProducerPrice,
					)
				}

				scaled := invoice.MonthlyKwh{
					Month:           m.Month,
					EnergyPriceCt:   mEnergyPriceCt,
					ProducerPriceCt: mProducerPriceCt,
				}
				if totalMonthlyC > 0 {
					scaled.ConsumptionKwh = m.ConsumptionKwh * effectiveConsumption / totalMonthlyC
				}
				if totalMonthlyG > 0 {
					scaled.GenerationKwh = m.GenerationKwh * generationKwh / totalMonthlyG
				}
				monthlyItems = append(monthlyItems, scaled)
			}

			// For multi-month billing with a tariff schedule, recompute the billing
			// amounts from the per-month totals (each month × its own tariff price).
			if len(monthlyItems) > 1 && priceTariff != nil {
				var totalEnergyEur, totalGenEur float64
				for _, m := range monthlyItems {
					totalEnergyEur += m.ConsumptionKwh * m.EnergyPriceCt / 100
					totalGenEur += m.GenerationKwh * m.ProducerPriceCt / 100
				}
				energyOnlyNet = totalEnergyEur
				consumptionNet = totalEnergyEur + meterFeeTotal + participationFeeTotal + zpGebuehrTotal + extraMeterTotal + serviceFeeBezugTotal + serviceFeeEinspeisungTotal
				generationCredit = totalGenEur
				netAmount = consumptionNet - generationCredit
			}
		}

		// Determine document type: credit note for pure producers when EEG has credit notes enabled
		isPureProducer := consumptionKwh == 0 && generationKwh > 0
		isCreditNote := isPureProducer && eeg.GenerateCreditNotes

		// ── Werbebonus (Migration 114) — manually-granted flat referral credit ──
		// Admin-granted via /eegs/{eegID}/referrals/{id}/grant-bonus, applied in full
		// to the referrer's next billing run regardless of size (may push the Saldo
		// negative on a small Rechnung, or enlarge a Gutschrift — both intentional).
		// Deliberately kept OUT of consumptionNet/generationCredit and out of the VAT
		// calculation entirely: it's a referral incentive, not a price reduction on the
		// electricity delivered, so it must not shrink the taxable Bezug/Einspeisung
		// basis. It is applied once, as a flat gross amount, to totalAmount at the very
		// end (after Bezug and Einspeisung — including VAT — are fully computed), and
		// shown on the document as its own closing line just above the final Saldo.
		// See BackfillSplitAmounts and EAImportPreview (repository/ea.go) for the two
		// places that must independently know about this amount — it is intentionally
		// NOT folded into ConsumptionNetAmount/GenerationNetAmount (invoice.go), so a
		// bonus gets its own booking line in the E/A-Buchhaltung import instead of
		// silently reducing (or being dropped from) the Bezug/Einspeisung booking.
		var werbebonusAmount float64
		var werbebonusBonusIDs []uuid.UUID
		if s.referralBonusRepo != nil {
			if gross, ids, err := s.referralBonusRepo.SumPendingForMember(ctx, eegID, sum.MemberID); err == nil && gross > 0 {
				werbebonusAmount = gross
				werbebonusBonusIDs = ids
			}
		}

		// ── Meter points (for invoice imprint) ────────────────────────────────
		consumptionMPs, generationMPs := s.meterPointKwhBreakdown(ctx, sum.MemberID, effectiveStart, effectiveEnd, consumptionKwh, generationKwh)

		// ── VAT calculation — consumption and generation are independent ───────
		// Consumption (Bezug): EEG-level VAT (§ 6 exempt if Kleinunternehmer, 20% if VAT-registered)
		// Generation (Einspeisung): member-specific VAT per Austrian EEG law:
		//   - pauschalierter Landwirt (§ 22 UStG): 13 % on Gutschrift/Einspeisung credit
		//   - Unternehmen/Gemeinde (BgA) with UID: Reverse Charge § 19 Abs. 1d UStG i.V.m. § 2 Z 2 UStBBKV, 0% on document
		//   - all others: 0 % (exempt)
		consumptionVatPct := 0.0
		consumptionVatAmount := 0.0
		consumptionGross := consumptionNet
		if eeg.UseVat && consumptionNet != 0 {
			consumptionVatPct = eeg.VatPct
			consumptionVatAmount = consumptionNet * eeg.VatPct / 100
			consumptionGross = consumptionNet + consumptionVatAmount
		}

		generationVatPct := 0.0
		generationVatAmount := 0.0
		generationGross := generationCredit
		generationVatText := ""
		generationRC := false
		if generationKwh > 0 && memberErr == nil {
			generationVatText = invoice.GenerationVATText(member)
			generationVatPct = invoice.GenerationVATPct(member)
			generationRC = invoice.GenerationReverseCharge(member)
			if generationVatPct > 0 {
				generationVatAmount = generationCredit * generationVatPct / 100
				generationGross = generationCredit + generationVatAmount
			}
		}

		// Werbebonus applied last, flat and VAT-free, straight off the energy saldo.
		totalAmount := consumptionGross - generationGross - werbebonusAmount
		vatAmount := consumptionVatAmount + generationVatAmount
		vatPctApplied := consumptionVatPct // EEG-level rate (for DATEV / summary)

		// § 19 Abs. 1d UStG i.V.m. § 2 Z 2 UStBBKV (Reverse Charge on consumption): applies when a VAT-registered EEG
		// delivers electricity to a VAT-registered business (Unternehmen/Gemeinde BgA with UID).
		// The EEG still shows and remits 20% VAT, but the invoice must note the Steuerschuldübergang.
		consumptionReverseCharge := false
		if eeg.UseVat && memberErr == nil && member.UidNummer != "" {
			role := member.BusinessRole
			if role != "privat" && role != "gemeinde_hoheitlich" && role != "landwirt_pauschaliert" {
				consumptionReverseCharge = true
			}
		}

		vatOpts := invoice.VATOptions{
			UseVat:                     eeg.UseVat,
			VatPct:                     eeg.VatPct,
			ConsumptionKwh:             consumptionKwh,
			GenerationKwh:              generationKwh,
			ConsumptionNet:             consumptionNet,
			GenerationNet:              generationCredit,
			EnergyPrice:                energyPriceCt,
			ProducerPrice:              producerPriceCt,
			ConsumptionVatPct:          consumptionVatPct,
			ConsumptionVatAmount:       consumptionVatAmount,
			ConsumptionGross:           consumptionGross,
			GenerationVatPct:           generationVatPct,
			GenerationVatAmount:        generationVatAmount,
			GenerationGross:            generationGross,
			GenerationVatText:          generationVatText,
			ConsumptionReverseCharge:   consumptionReverseCharge,
			GenerationReverseCharge:    generationRC,
			ConsumptionMeterPointKwh:   consumptionMPs,
			GenerationMeterPointKwh:    generationMPs,
			MonthlyLineItems:           monthlyItems,
			EnergyNet:                  energyOnlyNet,
			MeterFeeEur:                meterFee,
			ParticipationFeeEur:        participationFee,
			FeeMonths:                  feeMonths,
			ZaehlpunktsGebuehrEur:      zpGebuehr,
			ZaehlpunktsGebuehrCount:    activeZPCount,
			ZaehlpunktsGebuehrTotal:    zpGebuehrTotal,
			ExtraMeterLines:            extraMeterLines,
			ServiceFeeBezugKwh:         consumptionKwh,
			ServiceFeeBezugCtKwh:       serviceFeeBezugRate,
			ServiceFeeBezugTotal:       serviceFeeBezugTotal,
			ServiceFeeEinspeisungKwh:   generationKwh,
			ServiceFeeEinspeisungCtKwh: serviceFeeEinspeisungRate,
			ServiceFeeEinspeisungTotal: serviceFeeEinspeisungTotal,
			WerbebonusTotal:            werbebonusAmount,
		}

		inv := &domain.Invoice{
			MemberID:             sum.MemberID,
			EegID:                eegID,
			PeriodStart:          effectiveStart,
			PeriodEnd:            effectiveEnd,
			TotalKwh:             consumptionKwh,
			TotalAmount:          totalAmount,
			NetAmount:            consumptionNet - generationCredit - werbebonusAmount,
			VatAmount:            vatAmount,
			VatPctApplied:        vatPctApplied,
			ConsumptionKwh:       consumptionKwh,
			GenerationKwh:        generationKwh,
			ConsumptionNetAmount: consumptionNet,
			GenerationNetAmount:  generationCredit,
			ConsumptionVatPct:    consumptionVatPct,
			ConsumptionVatAmount: consumptionVatAmount,
			GenerationVatPct:     generationVatPct,
			GenerationVatAmount:  generationVatAmount,
			PdfPath:              "",
			Status:               "draft",
			DocumentType:         "invoice",
		}
		if isCreditNote {
			inv.DocumentType = "credit_note"
		}
		invLines := buildInvoiceLines(lineInput{
			EffectiveConsumptionKwh: effectiveConsumption, GrossConsumptionKwh: consumptionKwh, FreeKwh: freeKwh, DiscountPct: discountPct,
			EnergyOnlyNet: energyOnlyNet, EnergyPriceCt: energyPriceCt, Monthly: monthlyItems,
			MeterFee: meterFee, MeterFeeTotal: meterFeeTotal, ParticipationFee: participationFee, ParticipationFeeTotal: participationFeeTotal,
			FeeMonths: feeMonths, ZpFee: zpGebuehr, ZpCount: activeZPCount, ZpFeeTotal: zpGebuehrTotal, ExtraMeters: extraMeterLines,
			ServiceBezugKwh: consumptionKwh, ServiceBezugCtKwh: serviceFeeBezugRate, ServiceBezugTotal: serviceFeeBezugTotal,
			ServiceEinspKwh: generationKwh, ServiceEinspCtKwh: serviceFeeEinspeisungRate, ServiceEinspTotal: serviceFeeEinspeisungTotal,
			GenerationKwh: generationKwh, GenerationCredit: generationCredit, ProducerPriceCt: producerPriceCt,
			ConsumptionVatPct: consumptionVatPct, GenerationVatPct: generationVatPct, Werbebonus: werbebonusAmount,
			PeriodStart: effectiveStart, PeriodEnd: effectiveEnd,
		})
		if !opts.Preview {
			inv.BillingRunID = &run.ID
			if err := s.invoiceRepo.Create(ctx, inv); err != nil {
				return nil, fmt.Errorf("create invoice for member %s: %w", sum.MemberID, err)
			}
			if err := s.invoiceRepo.ReplaceLines(ctx, inv.ID, invLines); err != nil {
				return nil, fmt.Errorf("invoice lines for member %s: %w", sum.MemberID, err)
			}
			// Reserve the Werbebonus rows this invoice reflects — removes them from
			// SumPendingForMember's pool so a concurrent/later draft can't apply the
			// same bonus twice; they only flip to status=applied at run finalize
			// (FinalizeBillingRun). If this draft is later deleted instead, the
			// applied_invoice_id FK's ON DELETE SET NULL frees them again automatically.
			if len(werbebonusBonusIDs) > 0 && s.referralBonusRepo != nil {
				if err := s.referralBonusRepo.ReserveForInvoice(ctx, werbebonusBonusIDs, inv.ID); err != nil {
					slog.Error("failed to reserve referral bonus for invoice", "error", err, "invoice_id", inv.ID)
				}
			}
		}

		slog.Info("invoice created",
			"invoice_id", inv.ID,
			"member_id", sum.MemberID,
			"document_type", inv.DocumentType,
			"consumption_kwh", consumptionKwh,
			"generation_kwh", generationKwh,
			"consumption_net", consumptionNet,
			"generation_credit", generationCredit,
			"net_amount", netAmount,
			"total_amount", totalAmount,
			"vat_pct_applied", vatPctApplied,
		)

		if memberErr != nil {
			slog.Warn("failed to get member for PDF generation, skipping",
				"member_id", sum.MemberID,
				"invoice_id", inv.ID,
				"error", memberErr,
			)
			invoices = append(invoices, *inv)
			continue
		}

		// Amounts only — no chart history, no PDF.
		if opts.Preview && opts.SkipPDF {
			invoices = append(invoices, *inv)
			continue
		}

		// Fetch last 6 months of energy history for the bar chart.
		// Go back 5 full months before the billing period start so we end with the current period.
		historyFrom := time.Date(periodStart.Year(), periodStart.Month()-5, 1, 0, 0, 0, 0, time.UTC)
		individuell := eeg.InvoiceDesign == "individuell"
		chartHistory := s.chartHistory(ctx, sum.MemberID, historyFrom, periodEnd, individuell && eeg.InvoiceChartType == "percentage")

		// Generate PDF — credit note or regular invoice; "individuell" design uses
		// the themed renderers (see internal/invoice/pdf_theme.go) instead.
		var pdfData []byte
		if isCreditNote {
			if individuell {
				pdfData, err = invoice.GenerateCreditNotePDFThemed(inv, eeg, member, producerPriceCt, generationKwh, generationMPs, monthlyItems, chartHistory, invoice.ThemeFromEEG(eeg), werbebonusAmount)
			} else {
				pdfData, err = invoice.GenerateCreditNotePDF(inv, eeg, member, producerPriceCt, generationKwh, generationMPs, monthlyItems, chartHistory, werbebonusAmount)
			}
		} else if individuell {
			energyRows := s.energyPeriodRows(ctx, sum.MemberID, effectiveStart, effectiveEnd)
			generationRows := s.generationPeriodRows(ctx, sum.MemberID, effectiveStart, effectiveEnd)
			pdfData, err = invoice.GeneratePDFThemed(inv, eeg, member, vatOpts, chartHistory, energyRows, generationRows, invoice.ThemeFromEEG(eeg))
		} else {
			pdfData, err = invoice.GeneratePDF(inv, eeg, member, vatOpts, chartHistory)
		}
		if err != nil {
			slog.Warn("failed to generate PDF, skipping",
				"invoice_id", inv.ID,
				"error", err,
			)
			invoices = append(invoices, *inv)
			continue
		}

		if !opts.Preview {
			// Write PDF to disk
			pdfDir := filepath.Join(s.cfg.InvoiceDir, eegID.String())
			if err := os.MkdirAll(pdfDir, 0755); err != nil {
				slog.Warn("failed to create invoice directory, skipping PDF write",
					"dir", pdfDir,
					"error", err,
				)
				invoices = append(invoices, *inv)
				continue
			}

			pdfPath := filepath.Join(pdfDir, inv.ID.String()+".pdf")
			if err := os.WriteFile(pdfPath, pdfData, 0644); err != nil {
				slog.Warn("failed to write PDF file, skipping",
					"path", pdfPath,
					"error", err,
				)
				invoices = append(invoices, *inv)
				continue
			}

			// Update PDF path in DB
			inv.PdfPath = pdfPath
			if err := s.invoiceRepo.UpdatePdfPath(ctx, inv.ID, pdfPath); err != nil {
				slog.Warn("failed to update pdf_path in DB",
					"invoice_id", inv.ID,
					"error", err,
				)
			}

		}

		invoices = append(invoices, *inv)
	}

	run.InvoiceCount = len(invoices)
	for _, inv := range invoices {
		run.TotalAmount += inv.TotalAmount
	}

	return &RunResult{
		BillingRun:         run,
		Invoices:           invoices,
		ImbalanceWarning:   imbalanceWarning,
		ExtraMeterWarnings: extraMeterWarnings,
	}, nil
}

// RegeneratePDF re-runs the PDF generation for an existing invoice using current code and stored data.
// It overwrites the PDF file on disk but does not change any invoice amounts in the DB.
func (s *Service) RegeneratePDF(ctx context.Context, invoiceID uuid.UUID) ([]byte, error) {
	inv, err := s.invoiceRepo.GetByID(ctx, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("get invoice: %w", err)
	}
	eeg, err := s.eegRepo.GetByIDInternal(ctx, inv.EegID)
	if err != nil {
		return nil, fmt.Errorf("get eeg: %w", err)
	}
	member, err := s.memberRepo.GetByID(ctx, inv.MemberID)
	if err != nil {
		return nil, fmt.Errorf("get member: %w", err)
	}

	// inv.PeriodStart/End are bare dates (midnight UTC). Billing used Vienna-local day
	// boundaries with an inclusive end of day — rebuild the same window so a regenerated
	// PDF covers the whole last day too.
	periodStart := time.Date(inv.PeriodStart.Year(), inv.PeriodStart.Month(), inv.PeriodStart.Day(), 0, 0, 0, 0, viennaLoc)
	periodEnd := time.Date(inv.PeriodEnd.Year(), inv.PeriodEnd.Month(), inv.PeriodEnd.Day(), 23, 59, 59, 0, viennaLoc)

	// Re-fetch energy sums for this member/period to recover per-direction data
	sums, err := s.readingRepo.SumByMemberAndPeriod(ctx, inv.EegID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("sum readings: %w", err)
	}
	consumptionKwh := inv.ConsumptionKwh
	generationKwh := inv.GenerationKwh
	if consumptionKwh == 0 && generationKwh == 0 { // stored billed kWh are authoritative; re-sum only as fallback
		for _, s := range sums {
			if s.MemberID == inv.MemberID {
				consumptionKwh = s.ConsumptionKwh
				generationKwh = s.GenerationKwh
				break
			}
		}
	}

	// Meter points
	consumptionMPs, generationMPs := s.meterPointKwhBreakdown(ctx, inv.MemberID, periodStart, periodEnd, consumptionKwh, generationKwh)

	// Reconstruct net amounts from stored VAT data
	// NetAmount = ConsumptionNet - GenerationNet; VAT amounts are stored explicitly.
	consumptionVatPct := inv.ConsumptionVatPct
	consumptionVatAmount := inv.ConsumptionVatAmount
	generationVatPct := inv.GenerationVatPct
	generationVatAmount := inv.GenerationVatAmount

	var consumptionNet, generationNet float64
	if consumptionVatPct > 0 {
		consumptionNet = consumptionVatAmount * 100 / consumptionVatPct
		generationNet = consumptionNet - inv.NetAmount
	} else if generationVatPct > 0 {
		generationNet = generationVatAmount * 100 / generationVatPct
		consumptionNet = inv.NetAmount + generationNet
	} else {
		// Both 0%: fall back to stored net+kwh ratio to separate
		total := consumptionKwh + generationKwh
		if total > 0 {
			consumptionNet = inv.NetAmount * (consumptionKwh / total)
			generationNet = -inv.NetAmount * (generationKwh / total)
			if consumptionKwh == 0 {
				consumptionNet = 0
				generationNet = -inv.NetAmount
			} else if generationKwh == 0 {
				consumptionNet = inv.NetAmount
				generationNet = 0
			}
		} else {
			consumptionNet = inv.NetAmount
		}
	}
	consumptionGross := consumptionNet + consumptionVatAmount
	generationGross := generationNet + generationVatAmount

	// Re-detect reverse charge (current member/EEG state)
	consumptionReverseCharge := false
	if eeg.UseVat && member.UidNummer != "" {
		role := member.BusinessRole
		if role != "privat" && role != "gemeinde_hoheitlich" && role != "landwirt_pauschaliert" {
			consumptionReverseCharge = true
		}
	}

	// Reconstruct prices from stored amounts (best effort)
	energyPriceCt := eeg.EnergyPrice
	producerPriceCt := eeg.ProducerPrice
	if consumptionKwh > 0 {
		energyPriceCt = consumptionNet / consumptionKwh * 100
	}
	if generationKwh > 0 {
		producerPriceCt = generationNet / generationKwh * 100
	}

	generationVatText := ""
	generationRC := false
	if generationKwh > 0 {
		generationVatText = invoice.GenerationVATText(member)
		generationRC = invoice.GenerationReverseCharge(member)
	}

	// Best-effort fee split for display: RegeneratePDF only has the stored total ConsumptionNet,
	// not what fees actually applied at billing time (member Individualtarif overrides aren't
	// persisted per-invoice). Uses *current* EEG/meter-point state, same caveat as the price
	// reconstruction above.
	// Fee rates: EEG defaults, overridden per field by the member's resolved tariff plan
	// (Individualtarif > assigned plan > Standardtarif) — same cascade as RunBilling.
	meterFee, participationFee, zpGebuehr := eeg.MeterFeeEur, eeg.ParticipationFeeEur, eeg.ZaehlpunktsGebuehrEur
	serviceFeeBezugRate, serviceFeeEinspeisungRate := eeg.ServicegebuehrBezugCtKwh, eeg.ServicegebuehrEinspeisungCtKwh
	var priceTariff *domain.TariffSchedule
	if tariffs, terr := s.tariffRepo.LoadBillingTariffs(ctx, inv.EegID, periodStart, periodEnd); terr == nil && tariffs != nil {
		resolved := tariffs.Resolve(inv.MemberID)
		priceTariff = resolved.PriceTariff
		if v := resolved.MeterFeeEur; v != nil {
			meterFee = *v
		}
		if v := resolved.ParticipationFeeEur; v != nil {
			participationFee = *v
		}
		if v := resolved.ZaehlpunktsGebuehrEur; v != nil {
			zpGebuehr = *v
		}
		if v := resolved.ServicegebuehrBezugCtKwh; v != nil {
			serviceFeeBezugRate = *v
		}
		if v := resolved.ServicegebuehrEinspeisung; v != nil {
			serviceFeeEinspeisungRate = *v
		}
	}
	activeZPCount, _ := s.meterPointRepo.CountActiveByMember(ctx, inv.MemberID)
	regenFeeMonths := 1
	if eeg.FeeBillingMode == "per_month" {
		regenFeeMonths = calendarMonthsSpanned(periodStart, periodEnd)
	}
	zpGebuehrTotal := float64(activeZPCount) * zpGebuehr * float64(regenFeeMonths)
	// Zusatzzähler — same best-effort recompute-from-current-state caveat as the fees above.
	var extraMeterLines []invoice.ExtraMeterLine
	var extraMeterTotal float64
	if eeg.ExtraMetersEnabled {
		extraMeterLines, extraMeterTotal, _ = s.extraMeterAmounts(ctx, inv.MemberID, periodStart, periodEnd, energyPriceCt)
	}
	// Servicegebühr pro kWh — rate resolved above (current tariff state, best effort).
	serviceFeeBezugTotal := consumptionKwh * serviceFeeBezugRate / 100
	serviceFeeEinspeisungTotal := generationKwh * serviceFeeEinspeisungRate / 100
	feeTotal := (meterFee+participationFee)*float64(regenFeeMonths) + zpGebuehrTotal + extraMeterTotal + serviceFeeBezugTotal + serviceFeeEinspeisungTotal
	energyOnlyNet := consumptionNet - feeTotal
	if energyOnlyNet < 0 {
		energyOnlyNet = consumptionNet
	}
	// Displayed ct/kWh = energy only (the earlier estimate above still contained the fees).
	if consumptionKwh > 0 {
		energyPriceCt = energyOnlyNet / consumptionKwh * 100
	}

	// Monthly line items for multi-month invoices (without them the Monatsabrechnung of a
	// quarterly invoice shows 0 kWh / 0 €). Credit notes keep their single-month layout.
	var monthlyItems []invoice.MonthlyKwh
	if inv.DocumentType != "credit_note" && regenFeeMonthsSpan(periodStart, periodEnd) > 1 {
		monthlyItems = s.regenMonthlyItems(ctx, inv.MemberID, priceTariff, eeg, periodStart, periodEnd, consumptionKwh, generationKwh, energyOnlyNet, generationNet)
	}

	vatOpts := invoice.VATOptions{
		UseVat:                     eeg.UseVat,
		VatPct:                     eeg.VatPct,
		ConsumptionKwh:             consumptionKwh,
		GenerationKwh:              generationKwh,
		ConsumptionNet:             consumptionNet,
		GenerationNet:              generationNet,
		EnergyPrice:                energyPriceCt,
		ProducerPrice:              producerPriceCt,
		ConsumptionVatPct:          consumptionVatPct,
		ConsumptionVatAmount:       consumptionVatAmount,
		ConsumptionGross:           consumptionGross,
		GenerationVatPct:           generationVatPct,
		GenerationVatAmount:        generationVatAmount,
		GenerationGross:            generationGross,
		GenerationVatText:          generationVatText,
		ConsumptionReverseCharge:   consumptionReverseCharge,
		GenerationReverseCharge:    generationRC,
		ConsumptionMeterPointKwh:   consumptionMPs,
		GenerationMeterPointKwh:    generationMPs,
		EnergyNet:                  energyOnlyNet,
		MonthlyLineItems:           monthlyItems,
		MeterFeeEur:                meterFee,
		ParticipationFeeEur:        participationFee,
		FeeMonths:                  regenFeeMonths,
		ZaehlpunktsGebuehrEur:      zpGebuehr,
		ZaehlpunktsGebuehrCount:    activeZPCount,
		ZaehlpunktsGebuehrTotal:    zpGebuehrTotal,
		ExtraMeterLines:            extraMeterLines,
		ServiceFeeBezugKwh:         consumptionKwh,
		ServiceFeeBezugCtKwh:       serviceFeeBezugRate,
		ServiceFeeBezugTotal:       serviceFeeBezugTotal,
		ServiceFeeEinspeisungKwh:   generationKwh,
		ServiceFeeEinspeisungCtKwh: serviceFeeEinspeisungRate,
		ServiceFeeEinspeisungTotal: serviceFeeEinspeisungTotal,
	}

	// Energy history for chart
	historyFrom := time.Date(inv.PeriodStart.Year(), inv.PeriodStart.Month()-5, 1, 0, 0, 0, 0, time.UTC)
	individuell := eeg.InvoiceDesign == "individuell"
	chartHistory := s.chartHistory(ctx, inv.MemberID, historyFrom, inv.PeriodEnd, individuell && eeg.InvoiceChartType == "percentage")

	// Generate PDF
	isCreditNote := inv.DocumentType == "credit_note"
	var pdfData []byte
	if isCreditNote {
		// monthlyItems not available during regeneration — falls back to single-month layout.
		// werbebonusAmount is not reconstructed here (best-effort path, like the fee/price
		// reconstruction above — inv.NetAmount, not the pure ConsumptionNetAmount/
		// GenerationNetAmount, is what gets re-split) — a regenerated Gutschrift PDF folds
		// any Werbebonus back into the raw Einspeisung line instead of showing it
		// separately as its own closing row; the totals (inv.TotalAmount etc.) stay
		// correct either way since they come from stored fields, not from this recompute.
		if individuell {
			pdfData, err = invoice.GenerateCreditNotePDFThemed(inv, eeg, member, producerPriceCt, generationKwh, generationMPs, nil, chartHistory, invoice.ThemeFromEEG(eeg), 0)
		} else {
			pdfData, err = invoice.GenerateCreditNotePDF(inv, eeg, member, producerPriceCt, generationKwh, generationMPs, nil, chartHistory, 0)
		}
	} else if individuell {
		energyRows := s.energyPeriodRows(ctx, inv.MemberID, periodStart, periodEnd)
		generationRows := s.generationPeriodRows(ctx, inv.MemberID, periodStart, periodEnd)
		pdfData, err = invoice.GeneratePDFThemed(inv, eeg, member, vatOpts, chartHistory, energyRows, generationRows, invoice.ThemeFromEEG(eeg))
	} else {
		pdfData, err = invoice.GeneratePDF(inv, eeg, member, vatOpts, chartHistory)
	}
	if err != nil {
		return nil, fmt.Errorf("generate pdf: %w", err)
	}

	// Overwrite file on disk if path exists
	if inv.PdfPath != "" {
		if err := os.MkdirAll(filepath.Dir(inv.PdfPath), 0755); err == nil {
			_ = os.WriteFile(inv.PdfPath, pdfData, 0644)
		}
	}

	return pdfData, nil
}

func regenFeeMonthsSpan(start, end time.Time) int { return calendarMonthsSpanned(start, end) }

// regenMonthlyItems rebuilds the per-month Bezug/Einspeisung line items for a regenerated
// multi-month invoice. kWh are the stored billed totals split by each month's share of the
// readings; prices come from the member's tariff (time-of-use) like RunBilling and are then
// scaled so the rows add up exactly to the stored energy amounts (energyNet / generationNet).
func (s *Service) regenMonthlyItems(ctx context.Context, memberID uuid.UUID, priceTariff *domain.TariffSchedule, eeg *domain.EEG, start, end time.Time, consKwh, genKwh, energyNet, generationNet float64) []invoice.MonthlyKwh {
	raw, err := s.readingRepo.MonthlySummaryForMember(ctx, memberID, start, end)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var totC, totG float64
	for _, m := range raw {
		totC += m.ConsumptionKwh
		totG += m.GenerationKwh
	}
	items := make([]invoice.MonthlyKwh, 0, len(raw))
	for _, m := range raw {
		monthStart := time.Date(m.Month.Year(), m.Month.Month(), 1, 0, 0, 0, 0, viennaLoc)
		monthEnd := monthStart.AddDate(0, 1, 0)
		if monthStart.Before(start) {
			monthStart = start
		}
		if exclEnd := end.Add(time.Second); monthEnd.After(exclEnd) {
			monthEnd = exclEnd
		}
		cPrice, gPrice := eeg.EnergyPrice, eeg.ProducerPrice
		if priceTariff != nil && len(priceTariff.Entries) > 0 {
			if tou, terr := s.readingRepo.SumTOUForMember(ctx, priceTariff.ID, memberID, monthStart, monthEnd); terr == nil {
				consEur, genEur := tou.ConsumptionEur, tou.GenerationEur
				if unc := m.ConsumptionKwh - tou.CoveredConsumptionKwh; unc > 0 {
					consEur += unc * eeg.EnergyPrice / 100
				}
				if unc := m.GenerationKwh - tou.CoveredGenerationKwh; unc > 0 {
					genEur += unc * eeg.ProducerPrice / 100
				}
				if m.ConsumptionKwh > 0 {
					cPrice = consEur / m.ConsumptionKwh * 100
				}
				if m.GenerationKwh > 0 {
					gPrice = genEur / m.GenerationKwh * 100
				}
			} else {
				cPrice, gPrice = tariffWeightedPrice(priceTariff.Entries, monthStart, monthEnd, eeg.EnergyPrice, eeg.ProducerPrice)
			}
		}
		it := invoice.MonthlyKwh{Month: m.Month, EnergyPriceCt: cPrice, ProducerPriceCt: gPrice}
		if totC > 0 {
			it.ConsumptionKwh = m.ConsumptionKwh * consKwh / totC
		}
		if totG > 0 {
			it.GenerationKwh = m.GenerationKwh * genKwh / totG
		}
		items = append(items, it)
	}
	// Scale prices so the rows reproduce the stored amounts.
	var sumC, sumG float64
	for _, it := range items {
		sumC += it.ConsumptionKwh * it.EnergyPriceCt / 100
		sumG += it.GenerationKwh * it.ProducerPriceCt / 100
	}
	for i := range items {
		if sumC > 0 && energyNet > 0 {
			items[i].EnergyPriceCt *= energyNet / sumC
		}
		if sumG > 0 && generationNet > 0 {
			items[i].ProducerPriceCt *= generationNet / sumG
		}
	}
	return items
}

// calendarMonthsSpanned returns how many Vienna calendar months the period
// [start, end] touches (each started month counts fully). Used for per_month
// fixed-fee billing.
func calendarMonthsSpanned(start, end time.Time) int {
	s := start.In(viennaLoc)
	e := end.In(viennaLoc)
	n := (e.Year()-s.Year())*12 + int(e.Month()) - int(s.Month()) + 1
	if n < 1 {
		n = 1
	}
	return n
}

// tariffWeightedPrice computes energy and producer prices from tariff entries weighted by time overlap
// with the billing period. Uncovered portions use the fallback flat prices.
// Only used as an emergency fallback when the true time-of-use query (SumTOUForMember)
// fails — TOU prices each reading with the entry covering its own timestamp, whereas
// this blend ignores the member's load profile.
func tariffWeightedPrice(entries []domain.TariffEntry, start, end time.Time, fallbackEnergy, fallbackProducer float64) (energyPrice, producerPrice float64) {
	totalSecs := end.Sub(start).Seconds()
	if totalSecs <= 0 || len(entries) == 0 {
		return fallbackEnergy, fallbackProducer
	}
	var coveredSecs float64
	for _, e := range entries {
		oStart, oEnd := start, end
		if e.ValidFrom.After(oStart) {
			oStart = e.ValidFrom
		}
		if e.ValidUntil.Before(oEnd) {
			oEnd = e.ValidUntil
		}
		if oEnd.After(oStart) {
			overlap := oEnd.Sub(oStart).Seconds()
			coveredSecs += overlap
			w := overlap / totalSecs
			energyPrice += e.EnergyPrice * w
			producerPrice += e.ProducerPrice * w
		}
	}
	// Blend in flat prices for any uncovered fraction of the period
	uncoveredFrac := (totalSecs - coveredSecs) / totalSecs
	if uncoveredFrac > 0 {
		energyPrice += fallbackEnergy * uncoveredFrac
		producerPrice += fallbackProducer * uncoveredFrac
	}
	return
}
