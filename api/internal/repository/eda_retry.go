package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RetryInfo is the re-registration state of an EC_REQ_ONL process (migration 20261213120000).
type RetryInfo struct {
	ProcessID uuid.UUID
	UsedAt    *time.Time
	Attempt   int
}

func hashRetryToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IssueRetryToken creates a new one-time token for the process and stores only its hash.
// attempt = number of failed registrations so far (1 = first rejection).
func (r *EDAProcessRepository) IssueRetryToken(ctx context.Context, id uuid.UUID) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	_, err := r.db.Exec(ctx,
		`UPDATE eda_processes SET retry_token_hash = $2, retry_used_at = NULL WHERE id = $1`,
		id, hashRetryToken(token))
	if err != nil {
		return "", err
	}
	return token, nil
}

// FindByRetryToken returns the process belonging to the token, or pgx.ErrNoRows.
func (r *EDAProcessRepository) FindByRetryToken(ctx context.Context, token string) (*RetryInfo, error) {
	var ri RetryInfo
	err := r.db.QueryRow(ctx,
		`SELECT id, retry_used_at, retry_attempt FROM eda_processes WHERE retry_token_hash = $1`,
		hashRetryToken(token)).Scan(&ri.ProcessID, &ri.UsedAt, &ri.Attempt)
	if err != nil {
		return nil, err
	}
	return &ri, nil
}

// ClaimRetry marks the token as used; false if it was already redeemed (single use).
func (r *EDAProcessRepository) ClaimRetry(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx,
		`UPDATE eda_processes SET retry_used_at = now() WHERE id = $1 AND retry_used_at IS NULL`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseRetry undoes ClaimRetry when creating the new registration failed.
func (r *EDAProcessRepository) ReleaseRetry(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE eda_processes SET retry_used_at = NULL WHERE id = $1`, id)
	return err
}

// SetRetryAttempt records how many registration attempts led to this process.
func (r *EDAProcessRepository) SetRetryAttempt(ctx context.Context, id uuid.UUID, attempt int) error {
	_, err := r.db.Exec(ctx, `UPDATE eda_processes SET retry_attempt = $2 WHERE id = $1`, id, attempt)
	return err
}

// RetryAttempt returns the stored attempt counter of a process.
func (r *EDAProcessRepository) RetryAttempt(ctx context.Context, id uuid.UUID) int {
	var n int
	if err := r.db.QueryRow(ctx, `SELECT retry_attempt FROM eda_processes WHERE id = $1`, id).Scan(&n); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0
	}
	return n
}
