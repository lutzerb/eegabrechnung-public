package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EmailOutboxRepository persists mails that could not be delivered due to a
// temporary SMTP error (Migration 127) so the mailqueue sender can retry them.
type EmailOutboxRepository struct {
	db *pgxpool.Pool
}

func NewEmailOutboxRepository(db *pgxpool.Pool) *EmailOutboxRepository {
	return &EmailOutboxRepository{db: db}
}

type OutboxItem struct {
	ID         uuid.UUID
	EegID      uuid.UUID
	EmailType  string
	ToAddress  string
	Subject    string
	MemberID   *uuid.UUID
	InvoiceID  *uuid.UUID
	CampaignID *uuid.UUID
	Msg        []byte
	Attempts   int
	LastError  string
	CreatedAt  time.Time
}

// OutboxStatus summarises the queue of one EEG for the admin UI.
type OutboxStatus struct {
	Pending       int        `json:"pending"`
	Failed        int        `json:"failed"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
}

func (r *EmailOutboxRepository) Enqueue(ctx context.Context, it OutboxItem, firstError string, nextAttempt time.Time) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO email_outbox (eeg_id, email_type, to_address, subject, member_id, invoice_id, campaign_id, msg, last_error, next_attempt_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		it.EegID, it.EmailType, it.ToAddress, it.Subject, it.MemberID, it.InvoiceID, it.CampaignID, it.Msg, firstError, nextAttempt)
	if err != nil {
		return fmt.Errorf("enqueue: %w", err)
	}
	return nil
}

// DueEEGs returns EEGs having at least one pending message that is due.
func (r *EmailOutboxRepository) DueEEGs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := r.db.Query(ctx, `SELECT DISTINCT eeg_id FROM email_outbox WHERE status = 'pending' AND next_attempt_at <= NOW()`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListDue returns up to limit due pending messages of an EEG, oldest first.
func (r *EmailOutboxRepository) ListDue(ctx context.Context, eegID uuid.UUID, limit int) ([]OutboxItem, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, eeg_id, email_type, to_address, subject, member_id, invoice_id, campaign_id, msg, attempts, last_error, created_at
		FROM email_outbox
		WHERE eeg_id = $1 AND status = 'pending' AND next_attempt_at <= NOW()
		ORDER BY created_at, id LIMIT $2`, eegID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxItem
	for rows.Next() {
		var it OutboxItem
		if err := rows.Scan(&it.ID, &it.EegID, &it.EmailType, &it.ToAddress, &it.Subject, &it.MemberID, &it.InvoiceID, &it.CampaignID, &it.Msg, &it.Attempts, &it.LastError, &it.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Finish marks a message sent or failed and drops the stored message body.
func (r *EmailOutboxRepository) Finish(ctx context.Context, id uuid.UUID, status, errMsg string) error {
	_, err := r.db.Exec(ctx, `UPDATE email_outbox SET status=$2, last_error=$3, msg=NULL, finished_at=NOW(), attempts=attempts+1 WHERE id=$1`, id, status, errMsg)
	return err
}

// PauseEEG postpones every pending message of the EEG (a limit hit affects all
// of them) and records the error; bumps attempts of the message that failed.
func (r *EmailOutboxRepository) PauseEEG(ctx context.Context, eegID uuid.UUID, failedID *uuid.UUID, until time.Time, errMsg string) error {
	if failedID != nil {
		if _, err := r.db.Exec(ctx, `UPDATE email_outbox SET attempts = attempts + 1 WHERE id = $1`, *failedID); err != nil {
			return err
		}
	}
	_, err := r.db.Exec(ctx, `UPDATE email_outbox SET next_attempt_at=$2, last_error=$3 WHERE eeg_id=$1 AND status='pending'`, eegID, until, errMsg)
	return err
}

func (r *EmailOutboxRepository) Status(ctx context.Context, eegID uuid.UUID) (*OutboxStatus, error) {
	var st OutboxStatus
	err := r.db.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE status='pending'),
		       COUNT(*) FILTER (WHERE status='failed' AND finished_at > NOW() - INTERVAL '30 days'),
		       MIN(next_attempt_at) FILTER (WHERE status='pending'),
		       COALESCE((SELECT last_error FROM email_outbox WHERE eeg_id=$1 AND status='pending' AND last_error <> '' ORDER BY next_attempt_at LIMIT 1), '')
		FROM email_outbox WHERE eeg_id=$1`, eegID).Scan(&st.Pending, &st.Failed, &st.NextAttemptAt, &st.LastError)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// Backoff returns the wait before the next attempt after n failed attempts.
// Steps are long enough to outlast a daily quota reset.
func Backoff(attempts int) time.Duration {
	steps := []time.Duration{10 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour}
	if attempts < 1 {
		attempts = 1
	}
	if attempts > len(steps) {
		return steps[len(steps)-1]
	}
	return steps[attempts-1]
}

// PendingInvoiceIDs returns invoices that already wait in the outbox.
func (r *EmailOutboxRepository) PendingInvoiceIDs(ctx context.Context, eegID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := r.db.Query(ctx, `SELECT invoice_id FROM email_outbox WHERE eeg_id=$1 AND status='pending' AND invoice_id IS NOT NULL`, eegID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		m[id] = true
	}
	return m, rows.Err()
}
