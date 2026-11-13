package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ServiceBillingJob ist ein über die Service-API beauftragter Abrechnungslauf. Die Job-ID ist die öffentliche
// Lauf-ID; der eigentliche billing_run entsteht erst bei der Ausführung (billing_run_id).
type ServiceBillingJob struct {
	ID           uuid.UUID
	EegID        uuid.UUID
	APIKeyID     *uuid.UUID
	Status       string // queued | running | done | failed
	PeriodStart  time.Time
	PeriodEnd    time.Time
	BillingType  string
	MemberIDs    []uuid.UUID
	Force        bool
	AutoFinalize bool
	SendInvoices bool
	SyncChecksum *string
	BillingRunID *uuid.UUID
	Error        json.RawMessage
	Result       json.RawMessage
	CreatedAt    time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
}

type ServiceBillingJobRepository struct {
	db *pgxpool.Pool
}

func NewServiceBillingJobRepository(db *pgxpool.Pool) *ServiceBillingJobRepository {
	return &ServiceBillingJobRepository{db: db}
}

const jobCols = `id, eeg_id, api_key_id, status, period_start, period_end, billing_type, member_ids, force, auto_finalize,
	send_invoices, sync_checksum, billing_run_id, error, result, created_at, started_at, finished_at`

func scanJob(row pgx.Row, j *ServiceBillingJob) error {
	return row.Scan(&j.ID, &j.EegID, &j.APIKeyID, &j.Status, &j.PeriodStart, &j.PeriodEnd, &j.BillingType, &j.MemberIDs,
		&j.Force, &j.AutoFinalize, &j.SendInvoices, &j.SyncChecksum, &j.BillingRunID, &j.Error, &j.Result,
		&j.CreatedAt, &j.StartedAt, &j.FinishedAt)
}

// Create reiht einen Auftrag ein.
func (r *ServiceBillingJobRepository) Create(ctx context.Context, j *ServiceBillingJob) error {
	var members any
	if len(j.MemberIDs) > 0 {
		members = j.MemberIDs
	}
	return r.db.QueryRow(ctx,
		`INSERT INTO service_billing_jobs (eeg_id, api_key_id, period_start, period_end, billing_type, member_ids, force,
		        auto_finalize, send_invoices, sync_checksum)
		 VALUES ($1, $2, $3, $4, $5, $6::uuid[], $7, $8, $9, $10) RETURNING id, status, created_at`,
		j.EegID, j.APIKeyID, j.PeriodStart, j.PeriodEnd, j.BillingType, members, j.Force, j.AutoFinalize, j.SendInvoices, j.SyncChecksum,
	).Scan(&j.ID, &j.Status, &j.CreatedAt)
}

// Get liefert den Auftrag der EEG.
func (r *ServiceBillingJobRepository) Get(ctx context.Context, eegID, id uuid.UUID) (*ServiceBillingJob, error) {
	var j ServiceBillingJob
	err := scanJob(r.db.QueryRow(ctx, `SELECT `+jobCols+` FROM service_billing_jobs WHERE id = $1 AND eeg_id = $2`, id, eegID), &j)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &j, err
}

// List liefert Aufträge der EEG, neueste zuerst, keyset-paginiert nach (created_at, id).
func (r *ServiceBillingJobRepository) List(ctx context.Context, eegID uuid.UUID, afterT *time.Time, afterID *uuid.UUID, limit int) ([]ServiceBillingJob, error) {
	q := `SELECT ` + jobCols + ` FROM service_billing_jobs WHERE eeg_id = $1`
	args := []any{eegID}
	if afterT != nil && afterID != nil {
		q += ` AND (created_at, id) < ($2, $3)`
		args = append(args, *afterT, *afterID)
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %d`, limit+1)
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServiceBillingJob
	for rows.Next() {
		var j ServiceBillingJob
		if err := scanJob(rows, &j); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ClaimNext nimmt den ältesten eingereihten Auftrag und setzt ihn auf running. Je EEG läuft höchstens ein Auftrag
// gleichzeitig (auch über mehrere Service-Container hinweg: SKIP LOCKED + Advisory-Lock je EEG).
func (r *ServiceBillingJobRepository) ClaimNext(ctx context.Context) (*ServiceBillingJob, error) {
	var j ServiceBillingJob
	err := scanJob(r.db.QueryRow(ctx, `
		UPDATE service_billing_jobs SET status = 'running', started_at = now()
		WHERE id = (
		  SELECT q.id FROM service_billing_jobs q
		  WHERE q.status = 'queued'
		    AND NOT EXISTS (SELECT 1 FROM service_billing_jobs r WHERE r.eeg_id = q.eeg_id AND r.status = 'running')
		    AND pg_try_advisory_xact_lock(hashtext(q.eeg_id::text))
		  ORDER BY q.created_at
		  FOR UPDATE SKIP LOCKED
		  LIMIT 1)
		RETURNING `+jobCols), &j)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &j, err
}

// MarkDone speichert das Ergebnis eines erfolgreichen Laufs.
func (r *ServiceBillingJobRepository) MarkDone(ctx context.Context, id uuid.UUID, runID uuid.UUID, result json.RawMessage) error {
	_, err := r.db.Exec(ctx, `UPDATE service_billing_jobs SET status = 'done', billing_run_id = $2, result = $3, finished_at = now() WHERE id = $1`, id, runID, result)
	return err
}

// MarkFailed speichert den Fehler (Problem-JSON) eines fehlgeschlagenen Auftrags.
func (r *ServiceBillingJobRepository) MarkFailed(ctx context.Context, id uuid.UUID, problem json.RawMessage) error {
	_, err := r.db.Exec(ctx, `UPDATE service_billing_jobs SET status = 'failed', error = $2, finished_at = now() WHERE id = $1`, id, problem)
	return err
}

// FailInterrupted markiert Aufträge, die länger als maxAge im Zustand running hängen (Prozess beendet),
// als fehlgeschlagen. Ein halbfertiger Lauf wird dabei nicht neu gestartet (Rechnungsnummern!).
func (r *ServiceBillingJobRepository) FailInterrupted(ctx context.Context, maxAge time.Duration, problem json.RawMessage) (int64, error) {
	tag, err := r.db.Exec(ctx,
		`UPDATE service_billing_jobs SET status = 'failed', error = $2, finished_at = now()
		 WHERE status = 'running' AND started_at < now() - make_interval(secs => $1)`, maxAge.Seconds(), problem)
	return tag.RowsAffected(), err
}

// HasInFlightOverlap meldet, ob für die EEG bereits ein eingereihter/laufender Auftrag mit überlappendem Zeitraum
// und überschneidendem Umfang existiert (Typ- und Mitglieder-Logik wie BillingRunRepository.FindOverlap).
func (r *ServiceBillingJobRepository) HasInFlightOverlap(ctx context.Context, eegID uuid.UUID, start, end time.Time, billingType string, memberIDs []uuid.UUID) (*uuid.UUID, error) {
	var members any
	if len(memberIDs) > 0 {
		members = memberIDs
	}
	var id uuid.UUID
	err := r.db.QueryRow(ctx, `
		SELECT id FROM service_billing_jobs
		WHERE eeg_id = $1 AND status IN ('queued', 'running') AND NOT force
		  AND period_start < $3 AND period_end > $2
		  AND (billing_type = 'all' OR $4::text = 'all' OR billing_type = $4::text)
		  AND (member_ids IS NULL OR $5::uuid[] IS NULL OR member_ids && $5::uuid[])
		LIMIT 1`, eegID, start, end, billingType, members).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// Delete entfernt den Auftrag (nach dem Verwerfen eines Entwurfslaufs).
func (r *ServiceBillingJobRepository) Delete(ctx context.Context, eegID, id uuid.UUID) error {
	_, err := r.db.Exec(ctx, `DELETE FROM service_billing_jobs WHERE id = $1 AND eeg_id = $2`, id, eegID)
	return err
}

// GetByRunID liefert den Auftrag zu einem billing_run (nil/ErrNotFound, wenn der Lauf nicht über die API entstand).
func (r *ServiceBillingJobRepository) GetByRunID(ctx context.Context, eegID, runID uuid.UUID) (*ServiceBillingJob, error) {
	var j ServiceBillingJob
	err := scanJob(r.db.QueryRow(ctx, `SELECT `+jobCols+` FROM service_billing_jobs WHERE billing_run_id = $1 AND eeg_id = $2`, runID, eegID), &j)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &j, err
}
