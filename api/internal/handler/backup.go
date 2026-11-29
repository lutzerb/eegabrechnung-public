package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	"github.com/lutzerb/eegabrechnung/internal/safepath"
)

// Backup section keys, shared between the ?sections= query param, the
// EEGBackup.Included JSON field, and the frontend checkbox UI.
const (
	SectionMembers         = "members"
	SectionMeterPoints     = "meter_points"
	SectionTariffSchedules = "tariff_schedules"
	SectionBillingRuns     = "billing_runs"
	SectionInvoices        = "invoices"
	SectionParticipations  = "participations"
	SectionReadings        = "readings"
)

// AllBackupSections is the default/full set of sections, used when no
// selection is given (Export) and as the legacy-file fallback (Restore).
var AllBackupSections = []string{
	SectionMembers, SectionMeterPoints, SectionTariffSchedules,
	SectionBillingRuns, SectionInvoices, SectionParticipations, SectionReadings,
}

func isKnownSection(s string) bool {
	for _, k := range AllBackupSections {
		if s == k {
			return true
		}
	}
	return false
}

// EEGBackup is the JSON envelope for a full or partial EEG data export.
type EEGBackup struct {
	Version         string                         `json:"version"`
	CreatedAt       time.Time                      `json:"created_at"`
	Included        []string                       `json:"included,omitempty"`
	EEG             domain.EEG                     `json:"eeg"`
	Members         []domain.Member                `json:"members"`
	MeterPoints     []domain.MeterPoint            `json:"meter_points"`
	TariffSchedules []domain.TariffSchedule        `json:"tariff_schedules"`
	BillingRuns     []domain.BillingRun            `json:"billing_runs"`
	Invoices        []domain.Invoice               `json:"invoices"`
	Participations  []domain.EEGMeterParticipation `json:"participations"`
	Readings        []domain.EnergyReading         `json:"readings"`
}

// BackupHandler handles EEG data export and restore.
type BackupHandler struct {
	pool           *pgxpool.Pool
	eegRepo        *repository.EEGRepository
	memberRepo     *repository.MemberRepository
	meterPointRepo *repository.MeterPointRepository
	readingRepo    *repository.ReadingRepository
	invoiceRepo    *repository.InvoiceRepository
	billingRunRepo *repository.BillingRunRepository
	tariffRepo     *repository.TariffRepository
	participRepo   *repository.ParticipationRepository
}

func NewBackupHandler(
	pool *pgxpool.Pool,
	eegRepo *repository.EEGRepository,
	memberRepo *repository.MemberRepository,
	meterPointRepo *repository.MeterPointRepository,
	readingRepo *repository.ReadingRepository,
	invoiceRepo *repository.InvoiceRepository,
	billingRunRepo *repository.BillingRunRepository,
	tariffRepo *repository.TariffRepository,
	participRepo *repository.ParticipationRepository,
) *BackupHandler {
	return &BackupHandler{
		pool:           pool,
		eegRepo:        eegRepo,
		memberRepo:     memberRepo,
		meterPointRepo: meterPointRepo,
		readingRepo:    readingRepo,
		invoiceRepo:    invoiceRepo,
		billingRunRepo: billingRunRepo,
		tariffRepo:     tariffRepo,
		participRepo:   participRepo,
	}
}

// Export handles GET /api/v1/eegs/{eegID}/backup
//
//	@Summary		Export full or partial EEG data snapshot
//	@Description	Exports a JSON snapshot of EEG data. By default includes everything: members, meter points, tariff schedules, billing runs, invoices, participations, and energy readings. Pass ?sections=members,meter_points,... (comma-separated) to export only a subset. The file is returned as a downloadable attachment.
//	@Tags			System
//	@Produce		application/json
//	@Param			eegID		path		string	true	"EEG UUID"
//	@Param			sections	query		string	false	"Comma-separated list of sections to include (members,meter_points,tariff_schedules,billing_runs,invoices,participations,readings); omitted = all"
//	@Success		200		{object}	EEGBackup
//	@Failure		400		{object}	map[string]string
//	@Failure		404		{object}	map[string]string
//	@Failure		500		{object}	map[string]string
//	@Security		BearerAuth
//	@Router			/eegs/{eegID}/backup [get]
func (h *BackupHandler) Export(w http.ResponseWriter, r *http.Request) {
	claims := auth.ClaimsFromContext(r.Context())
	eegID, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}
	eeg, err := h.eegRepo.GetByID(r.Context(), eegID, claims.OrganizationID)
	if err != nil {
		jsonError(w, "EEG not found", http.StatusNotFound)
		return
	}

	included := AllBackupSections
	if raw := r.URL.Query().Get("sections"); raw != "" {
		var sel []string
		for _, tok := range strings.Split(raw, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if !isKnownSection(tok) {
				jsonError(w, "invalid section: "+tok, http.StatusBadRequest)
				return
			}
			sel = append(sel, tok)
		}
		if len(sel) == 0 {
			jsonError(w, "at least one section required", http.StatusBadRequest)
			return
		}
		included = sel
	}
	includedSet := make(map[string]bool, len(included))
	for _, s := range included {
		includedSet[s] = true
	}

	ctx := r.Context()

	members := []domain.Member{}
	if includedSet[SectionMembers] {
		members, err = h.memberRepo.ListByEeg(ctx, eegID)
		if err != nil {
			jsonError(w, "failed to load members: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if members == nil {
			members = []domain.Member{}
		}
	}

	meterPoints := []domain.MeterPoint{}
	if includedSet[SectionMeterPoints] {
		meterPoints, err = h.meterPointRepo.ListByEeg(ctx, eegID)
		if err != nil {
			jsonError(w, "failed to load meter points: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if meterPoints == nil {
			meterPoints = []domain.MeterPoint{}
		}
	}

	tariffSchedules := []domain.TariffSchedule{}
	if includedSet[SectionTariffSchedules] {
		// Load tariff schedules with their entries (default + member-specific Individualtarife).
		scheduleList, terr := h.tariffRepo.ListAllByEeg(ctx, eegID)
		if terr != nil {
			jsonError(w, "failed to load tariff schedules: "+terr.Error(), http.StatusInternalServerError)
			return
		}
		tariffSchedules = make([]domain.TariffSchedule, 0, len(scheduleList))
		for _, s := range scheduleList {
			full, ferr := h.tariffRepo.GetWithEntries(ctx, s.ID)
			if ferr != nil || full == nil {
				tariffSchedules = append(tariffSchedules, s)
				continue
			}
			tariffSchedules = append(tariffSchedules, *full)
		}
	}

	billingRuns := []domain.BillingRun{}
	if includedSet[SectionBillingRuns] {
		billingRuns, err = h.billingRunRepo.ListByEeg(ctx, eegID)
		if err != nil {
			jsonError(w, "failed to load billing runs: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if billingRuns == nil {
			billingRuns = []domain.BillingRun{}
		}
	}

	invoices := []domain.Invoice{}
	if includedSet[SectionInvoices] {
		invoices, err = h.invoiceRepo.ListByEeg(ctx, eegID)
		if err != nil {
			jsonError(w, "failed to load invoices: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if invoices == nil {
			invoices = []domain.Invoice{}
		}
	}

	participations := []domain.EEGMeterParticipation{}
	if includedSet[SectionParticipations] {
		participations, err = h.participRepo.ListByEEG(ctx, eegID)
		if err != nil {
			jsonError(w, "failed to load participations: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if participations == nil {
			participations = []domain.EEGMeterParticipation{}
		}
	}

	// Readings are NOT collected into a slice here (Fork, Patch 0042). An EEG can hold
	// close to a million of them; materialising the slice and then letting json.Encoder
	// buffer the whole marshalled document (SetIndent adds a second full buffer) is what
	// pushed the API container past its memory limit — it was OOMKilled before a single
	// byte went out. Everything below streams straight to the response with flat memory
	// instead. The JSON shape is identical to EEGBackup, so Restore is unaffected.

	filename := fmt.Sprintf("backup_%s_%s.json", eeg.Name, time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/json")
	setContentDisposition(w, "attachment", filename)

	// Der serverweite WriteTimeout (60s, main.go) gilt für die gesamte Antwort — ein
	// großer Export überschreitet ihn und brach bei exakt 1m0s mit "i/o timeout" ab.
	// Statt den globalen Wert anzuheben (er schützt jeden anderen Endpunkt), wird die
	// Frist hier laufend nachgesetzt: ein Client, der aufhört zu lesen, läuft weiterhin
	// in den Timeout, nur die Gesamtdauer ist frei.
	rc := http.NewResponseController(w)
	deadlineOK := true
	extendDeadline := func() {
		if !deadlineOK {
			return
		}
		if derr := rc.SetWriteDeadline(time.Now().Add(2 * time.Minute)); derr != nil {
			slog.Warn("backup: write deadline not extendable, server default applies",
				"eeg_id", eegID, "error", derr)
			deadlineOK = false
		}
	}
	extendDeadline()

	bw := bufio.NewWriterSize(w, 128<<10)
	writeVal := func(v any) error {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		_, werr := bw.Write(b)
		return werr
	}
	writeField := func(name string, v any) error {
		if _, werr := bw.WriteString(`,"` + name + `":`); werr != nil {
			return werr
		}
		return writeVal(v)
	}

	readingCount := 0
	err = func() error {
		if _, werr := bw.WriteString(`{"version":"1","created_at":`); werr != nil {
			return werr
		}
		if werr := writeVal(time.Now().UTC()); werr != nil {
			return werr
		}
		fields := []struct {
			name string
			val  any
		}{
			{"included", included},
			{"eeg", eeg},
			{"members", members},
			{"meter_points", meterPoints},
			{"tariff_schedules", tariffSchedules},
			{"billing_runs", billingRuns},
			{"invoices", invoices},
			{"participations", participations},
		}
		for _, f := range fields {
			if werr := writeField(f.name, f.val); werr != nil {
				return werr
			}
		}
		if _, werr := bw.WriteString(`,"readings":[`); werr != nil {
			return werr
		}
		if includedSet[SectionReadings] {
			if serr := h.readingRepo.StreamAllByEEG(ctx, eegID, func(rd domain.EnergyReading) error {
				if readingCount > 0 {
					if werr := bw.WriteByte(','); werr != nil {
						return werr
					}
				}
				readingCount++
				if readingCount%20000 == 0 {
					extendDeadline()
				}
				return writeVal(rd)
			}); serr != nil {
				return serr
			}
		}
		if _, werr := bw.WriteString("]}\n"); werr != nil {
			return werr
		}
		return bw.Flush()
	}()
	if err != nil {
		// Status and headers are already on the wire, so no error status can be sent any
		// more. Aborting the connection is the honest signal: the client sees a broken
		// transfer instead of a truncated file that looks like a backup.
		slog.Error("backup stream failed", "eeg_id", eegID, "readings_written", readingCount, "error", err)
		panic(http.ErrAbortHandler)
	}

	slog.Info("backup exported",
		"eeg_id", eegID,
		"included", included,
		"members", len(members),
		"meter_points", len(meterPoints),
		"readings", readingCount,
	)
}

// restoreSummary reports, per backup, which sections were actually written
// (and how many rows) versus left untouched because they weren't included
// in the uploaded backup file.
type restoreSummary struct {
	Restored map[string]int
	Skipped  []string
}

// Restore handles POST /api/v1/eegs/{eegID}/restore
//
//	@Summary		Restore EEG data from a backup snapshot
//	@Description	Restores EEG data from a previously exported JSON backup file. Runs inside a single database transaction. Only the sections present in the backup's "included" list are touched — a partial backup (e.g. Stammdaten only, no readings/invoices) leaves the target EEG's other sections completely untouched instead of deleting them. Legacy backup files without an "included" field are treated as full backups (all sections), matching the previous behavior. The backup file must be uploaded as multipart/form-data with field name 'file'. Only backup version '1' is supported.
//	@Tags			System
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			eegID	path		string	true	"EEG UUID"
//	@Param			file	formData	file	true	"JSON backup file (produced by the Export endpoint)"
//	@Success		200		{object}	map[string]any	"restored: counts per restored section; skipped: sections left untouched"
//	@Failure		400		{object}	map[string]string
//	@Failure		404		{object}	map[string]string
//	@Failure		500		{object}	map[string]string
//	@Security		BearerAuth
//	@Router			/eegs/{eegID}/restore [post]
func (h *BackupHandler) Restore(w http.ResponseWriter, r *http.Request) {
	// Restore replaces data wholesale: administrators only.
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	eegID := eeg.ID

	if err := parseMultipartLimited(w, r, 256<<20); err != nil {
		jsonError(w, "failed to parse multipart form", http.StatusBadRequest)
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		jsonError(w, "file field required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		jsonError(w, "failed to read backup file", http.StatusBadRequest)
		return
	}

	var backup EEGBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		jsonError(w, "invalid backup file: "+err.Error(), http.StatusBadRequest)
		return
	}
	if backup.Version != "1" {
		jsonError(w, fmt.Sprintf("unsupported backup version: %s", backup.Version), http.StatusBadRequest)
		return
	}

	// Legacy backups (no "included" field) are full backups - restore everything,
	// matching the previous unconditional behavior.
	included := backup.Included
	if included == nil {
		included = AllBackupSections
	} else {
		var known []string
		for _, s := range included {
			if isKnownSection(s) {
				known = append(known, s)
			}
		}
		included = known
	}
	includedSet := make(map[string]bool, len(included))
	for _, s := range included {
		includedSet[s] = true
	}
	isFull := len(includedSet) == len(AllBackupSections)

	backupEEGID := backup.EEG.ID
	if err := validateBackupEEGIDs(&backup, backupEEGID); err != nil {
		jsonError(w, "invalid backup file: "+err.Error(), http.StatusBadRequest)
		return
	}
	summary, err := h.restoreInTx(r.Context(), eegID, backupEEGID, &backup, includedSet, isFull)
	if err != nil {
		slog.Error("restore failed", "eeg_id", eegID, "error", err)
		jsonError(w, "restore failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	slog.Info("restore complete",
		"eeg_id", eegID,
		"restored", summary.Restored,
		"skipped", summary.Skipped,
	)
	jsonOK(w, map[string]any{
		"restored": summary.Restored,
		"skipped":  summary.Skipped,
	})
}

func (h *BackupHandler) restoreInTx(ctx context.Context, targetEEGID, backupEEGID uuid.UUID, backup *EEGBackup, included map[string]bool, isFull bool) (restoreSummary, error) {
	summary := restoreSummary{Restored: map[string]int{}}
	for _, s := range AllBackupSections {
		if !included[s] {
			summary.Skipped = append(summary.Skipped, s)
		}
	}

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return summary, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)

	// Deleting tariff schedules nulls members.tariff_schedule_id (ON DELETE SET NULL). When the
	// members section is not part of this restore, remember the current assignments so they can
	// be re-applied after the schedules are re-inserted (schedule IDs are preserved).
	keptAssignments := map[uuid.UUID]uuid.UUID{}
	if included[SectionTariffSchedules] && !included[SectionMembers] {
		arows, aerr := tx.Query(ctx,
			`SELECT id, tariff_schedule_id FROM members WHERE eeg_id = $1 AND tariff_schedule_id IS NOT NULL`, targetEEGID)
		if aerr != nil {
			return summary, fmt.Errorf("read tariff assignments: %w", aerr)
		}
		for arows.Next() {
			var mid, sid uuid.UUID
			if err := arows.Scan(&mid, &sid); err != nil {
				arows.Close()
				return summary, fmt.Errorf("scan tariff assignment: %w", err)
			}
			keptAssignments[mid] = sid
		}
		arows.Close()
		if err := arows.Err(); err != nil {
			return summary, fmt.Errorf("read tariff assignments: %w", err)
		}
	}

	// Delete existing EEG data in FK-safe order, only for included sections.
	// members/meter_points are only blind-deleted on a full restore: partial
	// deletes would cascade into non-included sections (see restoreInTx doc).
	var stmts []string
	if included[SectionReadings] {
		stmts = append(stmts, `DELETE FROM energy_readings WHERE meter_point_id IN (SELECT id FROM meter_points WHERE eeg_id = $1)`)
	}
	if included[SectionInvoices] {
		stmts = append(stmts, `DELETE FROM invoices WHERE eeg_id = $1`)
	}
	if included[SectionBillingRuns] {
		stmts = append(stmts, `DELETE FROM billing_runs WHERE eeg_id = $1`)
	}
	if included[SectionTariffSchedules] {
		stmts = append(stmts, `DELETE FROM tariff_entries WHERE schedule_id IN (SELECT id FROM tariff_schedules WHERE eeg_id = $1)`)
		stmts = append(stmts, `DELETE FROM tariff_schedules WHERE eeg_id = $1`)
	}
	if included[SectionParticipations] {
		stmts = append(stmts, `DELETE FROM eeg_meter_participations WHERE eeg_id = $1`)
	}
	if isFull && (included[SectionMeterPoints] || included[SectionMembers]) {
		// Both deletes below remove every meter point of the EEG (members cascade into
		// meter_points). Their registration periods would stay behind with
		// meter_point_id NULL, and still-open ones would keep the restored meter points
		// from getting a period of their own (one open period per Zählpunkt).
		stmts = append(stmts, `DELETE FROM meter_point_registration_periods WHERE eeg_id = $1`)
	}
	if included[SectionMeterPoints] && isFull {
		stmts = append(stmts, `DELETE FROM meter_points WHERE eeg_id = $1`)
	}
	if included[SectionMembers] && isFull {
		stmts = append(stmts, `DELETE FROM members WHERE eeg_id = $1`)
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(ctx, stmt, targetEEGID); err != nil {
			return summary, fmt.Errorf("delete step failed: %w", err)
		}
	}

	// Restore EEG settings (keep the target EEG ID).
	eeg := backup.EEG
	_, err = tx.Exec(ctx, `UPDATE eegs SET
		name = $1, netzbetreiber = $2, energy_price = $3, producer_price = $4,
		use_vat = $5, vat_pct = $6, meter_fee_eur = $7, free_kwh = $8,
		discount_pct = $9, participation_fee_eur = $10, billing_period = $11,
		invoice_number_prefix = $12, invoice_number_digits = $13, invoice_number_start = $14,
		invoice_pre_text = $15, invoice_post_text = $16, invoice_footer_text = $17,
		generate_credit_notes = $18, credit_note_number_prefix = $19, credit_note_number_digits = $20,
		iban = $21, bic = $22, sepa_creditor_id = $23,
		eda_transition_date = $24, eda_marktpartner_id = $25, eda_netzbetreiber_id = $26,
		accounting_revenue_account = $27, accounting_expense_account = $28,
		accounting_debitor_prefix = $29, datev_consultant_nr = $30, datev_client_nr = $31,
		strasse = $32, plz = $33, ort = $34, uid_nummer = $35,
		servicegebuehr_bezug_ct_kwh = $37, servicegebuehr_einspeisung_ct_kwh = $38
		WHERE id = $36`,
		eeg.Name, eeg.Netzbetreiber, eeg.EnergyPrice, eeg.ProducerPrice,
		eeg.UseVat, eeg.VatPct, eeg.MeterFeeEur, eeg.FreeKwh,
		eeg.DiscountPct, eeg.ParticipationFeeEur, eeg.BillingPeriod,
		eeg.InvoiceNumberPrefix, eeg.InvoiceNumberDigits, eeg.InvoiceNumberStart,
		eeg.InvoicePreText, eeg.InvoicePostText, eeg.InvoiceFooterText,
		eeg.GenerateCreditNotes, eeg.CreditNoteNumberPrefix, eeg.CreditNoteNumberDigits,
		eeg.IBAN, eeg.BIC, eeg.SepaCreditorID,
		eeg.EdaTransitionDate, eeg.EdaMarktpartnerID, eeg.EdaNetzbetreiberID,
		eeg.AccountingRevenueAccount, eeg.AccountingExpenseAccount,
		eeg.AccountingDebitorPrefix, eeg.DatevConsultantNr, eeg.DatevClientNr,
		eeg.Strasse, eeg.Plz, eeg.Ort, eeg.UidNummer,
		targetEEGID,
		eeg.ServicegebuehrBezugCtKwh, eeg.ServicegebuehrEinspeisungCtKwh,
	)
	if err != nil {
		return summary, fmt.Errorf("update EEG settings: %w", err)
	}

	// Every restored row belongs to the target EEG. EEG IDs inside the file were verified by
	// validateBackupEEGIDs, references to other rows are verified against the database below,
	// so a backup can never create or modify rows of another EEG or organization.
	_ = backupEEGID

	// Restore members. On a full restore the rows were just deleted above, so a
	// plain insert is correct. On a partial restore no delete ran (to avoid the
	// members->meter_points/invoices/tariff_schedules cascade wiping non-included
	// sections), so we upsert instead: members not present in the backup are left
	// untouched, and existing created_at is preserved for members that are.
	if included[SectionMembers] {
		for _, m := range backup.Members {
			if isFull {
				_, err = tx.Exec(ctx, `INSERT INTO members
					(id, eeg_id, mitglieds_nr, name1, name2, email, iban, strasse, plz, ort,
					 business_role, uid_nummer, use_vat, vat_pct, status, beitritt_datum, austritt_datum, created_at,
					 titel, telefon, kontoinhaber, bankname,
					 sepa_mandate_signed_at, sepa_mandate_signed_ip, sepa_mandate_text, sepa_mandate_quelle)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26)`,
					m.ID, targetEEGID, m.MitgliedsNr, m.Name1, m.Name2, m.Email, m.IBAN,
					m.Strasse, m.Plz, m.Ort, m.BusinessRole, m.UidNummer, m.UseVat, m.VatPct,
					m.Status, m.BeitrittsDatum, m.AustrittsDatum, m.CreatedAt,
					m.Titel, m.Telefon, m.Kontoinhaber, m.Bankname,
					m.SepaMandateSignedAt, m.SepaMandateSignedIP, m.SepaMandateText, m.SepaMandateQuelle,
				)
			} else {
				var ct pgconn.CommandTag
				ct, err = tx.Exec(ctx, `INSERT INTO members
					(id, eeg_id, mitglieds_nr, name1, name2, email, iban, strasse, plz, ort,
					 business_role, uid_nummer, use_vat, vat_pct, status, beitritt_datum, austritt_datum, created_at,
					 titel, telefon, kontoinhaber, bankname,
					 sepa_mandate_signed_at, sepa_mandate_signed_ip, sepa_mandate_text, sepa_mandate_quelle)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26)
					ON CONFLICT (id) DO UPDATE SET
						eeg_id = EXCLUDED.eeg_id, mitglieds_nr = EXCLUDED.mitglieds_nr,
						name1 = EXCLUDED.name1, name2 = EXCLUDED.name2, email = EXCLUDED.email,
						iban = EXCLUDED.iban, strasse = EXCLUDED.strasse, plz = EXCLUDED.plz, ort = EXCLUDED.ort,
						business_role = EXCLUDED.business_role, uid_nummer = EXCLUDED.uid_nummer,
						use_vat = EXCLUDED.use_vat, vat_pct = EXCLUDED.vat_pct, status = EXCLUDED.status,
						beitritt_datum = EXCLUDED.beitritt_datum, austritt_datum = EXCLUDED.austritt_datum,
						titel = EXCLUDED.titel, telefon = EXCLUDED.telefon,
						kontoinhaber = EXCLUDED.kontoinhaber, bankname = EXCLUDED.bankname,
						sepa_mandate_signed_at = EXCLUDED.sepa_mandate_signed_at,
						sepa_mandate_signed_ip = EXCLUDED.sepa_mandate_signed_ip,
						sepa_mandate_text = EXCLUDED.sepa_mandate_text,
						sepa_mandate_quelle = EXCLUDED.sepa_mandate_quelle
					WHERE members.eeg_id = EXCLUDED.eeg_id`,
					m.ID, targetEEGID, m.MitgliedsNr, m.Name1, m.Name2, m.Email, m.IBAN,
					m.Strasse, m.Plz, m.Ort, m.BusinessRole, m.UidNummer, m.UseVat, m.VatPct,
					m.Status, m.BeitrittsDatum, m.AustrittsDatum, m.CreatedAt,
					m.Titel, m.Telefon, m.Kontoinhaber, m.Bankname,
					m.SepaMandateSignedAt, m.SepaMandateSignedIP, m.SepaMandateText, m.SepaMandateQuelle,
				)
				if err == nil && ct.RowsAffected() == 0 {
					err = errForeignRow
				}
			}
			if err != nil {
				return summary, fmt.Errorf("insert member %s: %w", m.ID, err)
			}
		}
		summary.Restored[SectionMembers] = len(backup.Members)
	}

	// Restore meter points. Same full-vs-partial split as members, for the same
	// reason (meter_points cascades into energy_readings/eeg_meter_participations).
	if included[SectionMeterPoints] {
		ids := make([]uuid.UUID, 0, len(backup.MeterPoints))
		for _, mp := range backup.MeterPoints {
			ids = append(ids, mp.MemberID)
		}
		if err := requireOwned(ctx, tx, "members", targetEEGID, ids); err != nil {
			return summary, fmt.Errorf("meter_points: member_id: %w", err)
		}
		for _, mp := range backup.MeterPoints {
			if isFull {
				_, err = tx.Exec(ctx, `INSERT INTO meter_points
					(id, member_id, eeg_id, zaehlpunkt, energierichtung, verteilungsmodell,
					 zugeteilte_menge_pct, status, registriert_seit, created_at, strasse, plz, ort, umspannwerk, anlagenname)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
					mp.ID, mp.MemberID, targetEEGID, mp.Zaehlpunkt, mp.Energierichtung,
					mp.Verteilungsmodell, mp.ZugeteilteMenugePct, mp.Status, mp.RegistriertSeit, mp.CreatedAt,
					mp.Strasse, mp.Plz, mp.Ort, mp.Umspannwerk, mp.Anlagenname,
				)
			} else {
				var ct pgconn.CommandTag
				ct, err = tx.Exec(ctx, `INSERT INTO meter_points
					(id, member_id, eeg_id, zaehlpunkt, energierichtung, verteilungsmodell,
					 zugeteilte_menge_pct, status, registriert_seit, created_at, strasse, plz, ort, umspannwerk, anlagenname)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
					ON CONFLICT (id) DO UPDATE SET
						member_id = EXCLUDED.member_id, eeg_id = EXCLUDED.eeg_id, zaehlpunkt = EXCLUDED.zaehlpunkt,
						energierichtung = EXCLUDED.energierichtung, verteilungsmodell = EXCLUDED.verteilungsmodell,
						zugeteilte_menge_pct = EXCLUDED.zugeteilte_menge_pct, status = EXCLUDED.status,
						registriert_seit = EXCLUDED.registriert_seit,
						strasse = EXCLUDED.strasse, plz = EXCLUDED.plz, ort = EXCLUDED.ort,
						umspannwerk = EXCLUDED.umspannwerk, anlagenname = EXCLUDED.anlagenname
					WHERE meter_points.eeg_id = EXCLUDED.eeg_id`,
					mp.ID, mp.MemberID, targetEEGID, mp.Zaehlpunkt, mp.Energierichtung,
					mp.Verteilungsmodell, mp.ZugeteilteMenugePct, mp.Status, mp.RegistriertSeit, mp.CreatedAt,
					mp.Strasse, mp.Plz, mp.Ort, mp.Umspannwerk, mp.Anlagenname,
				)
				if err == nil && ct.RowsAffected() == 0 {
					err = errForeignRow
				}
			}
			if err != nil {
				return summary, fmt.Errorf("insert meter_point %s: %w", mp.ID, err)
			}
			if mp.RegistriertSeit != nil {
				if _, err := tx.Exec(ctx,
					`INSERT INTO meter_point_registration_periods (eeg_id, zaehlpunkt, meter_point_id, registriert_seit, consent_id, source)
					 SELECT $1, $2, $3, $4, $5, 'backfill'
					 WHERE NOT EXISTS (
					   SELECT 1 FROM meter_point_registration_periods
					   WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL
					 )`,
					targetEEGID, mp.Zaehlpunkt, mp.ID, mp.RegistriertSeit, mp.ConsentID,
				); err != nil {
					return summary, fmt.Errorf("open registration period for meter_point %s: %w", mp.ID, err)
				}
			}
		}
		summary.Restored[SectionMeterPoints] = len(backup.MeterPoints)
	}

	// Restore tariff schedules and entries.
	if included[SectionTariffSchedules] {
		// Legacy backups predate is_default: there, the single active EEG-wide plan was the default.
		anyDefault, legacyDefaultSet := false, false
		for _, s := range backup.TariffSchedules {
			if s.IsDefault {
				anyDefault = true
			}
		}
		var memberIDs []uuid.UUID
		for _, s := range backup.TariffSchedules {
			if s.MemberID != nil {
				memberIDs = append(memberIDs, *s.MemberID)
			}
		}
		if err := requireOwned(ctx, tx, "members", targetEEGID, memberIDs); err != nil {
			return summary, fmt.Errorf("tariff_schedules: member_id: %w", err)
		}
		for _, s := range backup.TariffSchedules {
			isDefault := s.IsDefault
			if !anyDefault && !legacyDefaultSet && s.MemberID == nil && s.IsActive {
				isDefault, legacyDefaultSet = true, true
			}
			_, err = tx.Exec(ctx, `INSERT INTO tariff_schedules
				(id, eeg_id, member_id, name, granularity, is_active, created_at,
				 free_kwh_override, discount_pct_override, meter_fee_eur_override,
				 participation_fee_eur_override, zaehlpunkts_gebuehr_eur_override,
				 servicegebuehr_bezug_ct_kwh_override, servicegebuehr_einspeisung_ct_kwh_override,
				 is_default)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
				s.ID, targetEEGID, s.MemberID, s.Name, s.Granularity, s.IsActive, s.CreatedAt,
				s.FreeKwhOverride, s.DiscountPctOverride, s.MeterFeeEurOverride,
				s.ParticipationFeeEurOverride, s.ZaehlpunktsGebuehrOverride,
				s.ServicegebuehrBezugCtKwhOverride, s.ServicegebuehrEinspeisungCtKwhOverride,
				isDefault,
			)
			if err != nil {
				return summary, fmt.Errorf("insert tariff_schedule %s: %w", s.ID, err)
			}
			for _, e := range s.Entries {
				_, err = tx.Exec(ctx, `INSERT INTO tariff_entries
					(id, schedule_id, valid_from, valid_until, energy_price, producer_price, created_at)
					VALUES ($1,$2,$3,$4,$5,$6,$7)`,
					e.ID, s.ID, e.ValidFrom, e.ValidUntil, e.EnergyPrice, e.ProducerPrice, e.CreatedAt,
				)
				if err != nil {
					return summary, fmt.Errorf("insert tariff_entry %s: %w", e.ID, err)
				}
			}
		}
		summary.Restored[SectionTariffSchedules] = len(backup.TariffSchedules)
	}

	// Re-apply member → tariff plan assignments now that members and schedules both exist.
	// Backup members win when the members section is restored; otherwise the assignments kept
	// from before the schedules were replaced are put back. The EXISTS guard skips assignments
	// whose schedule is not present in the target.
	assign := func(memberID, scheduleID uuid.UUID) error {
		_, err := tx.Exec(ctx,
			`UPDATE members SET tariff_schedule_id = $2
			 WHERE id = $1 AND eeg_id = $3 AND EXISTS (
			   SELECT 1 FROM tariff_schedules WHERE id = $2 AND eeg_id = $3 AND member_id IS NULL)`,
			memberID, scheduleID, targetEEGID)
		return err
	}
	if included[SectionMembers] {
		for _, m := range backup.Members {
			if m.TariffScheduleID != nil {
				if err := assign(m.ID, *m.TariffScheduleID); err != nil {
					return summary, fmt.Errorf("restore tariff assignment for member %s: %w", m.ID, err)
				}
			}
		}
	}
	for mid, sid := range keptAssignments {
		if err := assign(mid, sid); err != nil {
			return summary, fmt.Errorf("restore tariff assignment for member %s: %w", mid, err)
		}
	}

	// Restore billing runs.
	if included[SectionBillingRuns] {
		for _, br := range backup.BillingRuns {
			_, err = tx.Exec(ctx, `INSERT INTO billing_runs
				(id, eeg_id, period_start, period_end, status, created_at)
				VALUES ($1,$2,$3,$4,$5,$6)`,
				br.ID, targetEEGID, br.PeriodStart, br.PeriodEnd, br.Status, br.CreatedAt,
			)
			if err != nil {
				return summary, fmt.Errorf("insert billing_run %s: %w", br.ID, err)
			}
		}
		summary.Restored[SectionBillingRuns] = len(backup.BillingRuns)
	}

	// Restore invoices.
	if included[SectionInvoices] {
		var memberIDs, runIDs []uuid.UUID
		for _, inv := range backup.Invoices {
			memberIDs = append(memberIDs, inv.MemberID)
			if inv.BillingRunID != nil {
				runIDs = append(runIDs, *inv.BillingRunID)
			}
		}
		if err := requireOwned(ctx, tx, "members", targetEEGID, memberIDs); err != nil {
			return summary, fmt.Errorf("invoices: member_id: %w", err)
		}
		if err := requireOwned(ctx, tx, "billing_runs", targetEEGID, runIDs); err != nil {
			return summary, fmt.Errorf("invoices: billing_run_id: %w", err)
		}
		for _, inv := range backup.Invoices {
			_, err = tx.Exec(ctx, `INSERT INTO invoices
				(id, member_id, eeg_id, period_start, period_end, total_kwh, total_amount,
				 net_amount, vat_amount, vat_pct_applied, consumption_kwh, generation_kwh,
				 pdf_path, storno_pdf_path, sent_at, invoice_number, status, billing_run_id,
				 document_type, created_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
				inv.ID, inv.MemberID, targetEEGID,
				inv.PeriodStart, inv.PeriodEnd, inv.TotalKwh, inv.TotalAmount,
				inv.NetAmount, inv.VatAmount, inv.VatPctApplied, inv.ConsumptionKwh, inv.GenerationKwh,
				restoredInvoicePath(targetEEGID, inv.PdfPath), restoredInvoicePath(targetEEGID, inv.StornoPdfPath), inv.SentAt, inv.InvoiceNumber, inv.Status,
				inv.BillingRunID, inv.DocumentType, inv.CreatedAt,
			)
			if err != nil {
				return summary, fmt.Errorf("insert invoice %s: %w", inv.ID, err)
			}
		}
		summary.Restored[SectionInvoices] = len(backup.Invoices)
	}

	// Restore participation records.
	if included[SectionParticipations] {
		ids := make([]uuid.UUID, 0, len(backup.Participations))
		for _, p := range backup.Participations {
			ids = append(ids, p.MeterPointID)
		}
		if err := requireOwned(ctx, tx, "meter_points", targetEEGID, ids); err != nil {
			return summary, fmt.Errorf("participations: meter_point_id: %w", err)
		}
		for _, p := range backup.Participations {
			_, err = tx.Exec(ctx, `INSERT INTO eeg_meter_participations
				(id, eeg_id, meter_point_id, participation_factor, share_type,
				 valid_from, valid_until, notes, created_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				p.ID, targetEEGID, p.MeterPointID, p.ParticipationFactor, p.ShareType,
				p.ValidFrom, p.ValidUntil, p.Notes, p.CreatedAt,
			)
			if err != nil {
				return summary, fmt.Errorf("insert participation %s: %w", p.ID, err)
			}
		}
		summary.Restored[SectionParticipations] = len(backup.Participations)
	}

	// Restore energy readings.
	if included[SectionReadings] {
		ids := make([]uuid.UUID, 0, len(backup.Readings))
		for _, rd := range backup.Readings {
			ids = append(ids, rd.MeterPointID)
		}
		if err := requireOwned(ctx, tx, "meter_points", targetEEGID, ids); err != nil {
			return summary, fmt.Errorf("readings: meter_point_id: %w", err)
		}
		for _, rd := range backup.Readings {
			src := rd.Source
			if src == "" {
				src = "xlsx"
			}
			qual := rd.Quality
			if qual == "" {
				qual = "L0"
			}
			_, err = tx.Exec(ctx, `INSERT INTO energy_readings
				(meter_point_id, ts, wh_total, wh_community, wh_self, source, quality)
				VALUES ($1,$2,$3,$4,$5,$6,$7)
				ON CONFLICT (meter_point_id, ts) DO NOTHING`,
				rd.MeterPointID, rd.Ts, rd.WhTotal, rd.WhCommunity, rd.WhSelf, src, qual,
			)
			if err != nil {
				return summary, fmt.Errorf("insert reading: %w", err)
			}
		}
		summary.Restored[SectionReadings] = len(backup.Readings)
	}

	if err := tx.Commit(ctx); err != nil {
		return summary, err
	}
	return summary, nil
}

// errForeignRow is returned when a restore would overwrite a row that belongs to another EEG.
var errForeignRow = errors.New("ID gehört zu einer anderen EEG")

// validateBackupEEGIDs rejects backup files whose rows name any EEG other than the one the
// backup was taken from. The caller always writes to the EEG named in the URL; foreign EEG IDs
// inside the file are never legitimate.
func validateBackupEEGIDs(b *EEGBackup, backupEEGID uuid.UUID) error {
	bad := func(what string, id uuid.UUID) error {
		if id != backupEEGID {
			return fmt.Errorf("%s verweist auf eine fremde EEG", what)
		}
		return nil
	}
	for _, m := range b.Members {
		if err := bad("Mitglied", m.EegID); err != nil {
			return err
		}
	}
	for _, mp := range b.MeterPoints {
		if err := bad("Zählpunkt", mp.EegID); err != nil {
			return err
		}
	}
	for _, s := range b.TariffSchedules {
		if err := bad("Tarifplan", s.EegID); err != nil {
			return err
		}
	}
	for _, br := range b.BillingRuns {
		if err := bad("Abrechnungslauf", br.EegID); err != nil {
			return err
		}
	}
	for _, inv := range b.Invoices {
		if err := bad("Rechnung", inv.EegID); err != nil {
			return err
		}
	}
	for _, p := range b.Participations {
		if err := bad("Mehrfachteilnahme", p.EegID); err != nil {
			return err
		}
	}
	return nil
}

// requireOwned checks that every ID in ids is a row of table (members, meter_points or
// billing_runs; fixed names, never user input) that belongs to the EEG. Called inside the
// restore transaction, so rows inserted earlier in the same restore count as present.
func requireOwned(ctx context.Context, tx pgx.Tx, table string, eegID uuid.UUID, ids []uuid.UUID) error {
	uniq := make(map[uuid.UUID]struct{}, len(ids))
	list := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, seen := uniq[id]; !seen {
			uniq[id] = struct{}{}
			list = append(list, id)
		}
	}
	if len(list) == 0 {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE eeg_id = $1 AND id = ANY($2)", eegID, list).Scan(&n); err != nil {
		return err
	}
	if n != len(list) {
		return errors.New("Verweis auf einen Datensatz außerhalb dieser EEG")
	}
	return nil
}

// restoredInvoicePath keeps a PDF path from a backup only if it lies in the target EEG's invoice
// directory. Backup files are untrusted input: a path like /proc/self/environ would otherwise be
// served by the invoice download (or overwritten by PDF regeneration). Dropped paths simply mean
// "no PDF stored"; the PDF can be regenerated.
func restoredInvoicePath(eegID uuid.UUID, p string) string {
	if p != "" && safepath.Within(filepath.Join(safepath.InvoiceDir(), eegID.String()), p) {
		return p
	}
	return ""
}
