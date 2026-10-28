package repository

// Mail settings of an EEG that live outside the big EEG scan in eeg.go.

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// MailSignature returns eegs.mail_signature ("" = default closing line).
func (r *EEGRepository) MailSignature(ctx context.Context, eegID uuid.UUID) (string, error) {
	var sig string
	if err := r.db.QueryRow(ctx, `SELECT mail_signature FROM eegs WHERE id = $1`, eegID).Scan(&sig); err != nil {
		return "", fmt.Errorf("get mail_signature: %w", err)
	}
	return sig, nil
}

// SetMailSignature stores the closing line ("" = default).
func (r *EEGRepository) SetMailSignature(ctx context.Context, eegID uuid.UUID, sig string) error {
	if _, err := r.db.Exec(ctx, `UPDATE eegs SET mail_signature = $2 WHERE id = $1`, eegID, sig); err != nil {
		return fmt.Errorf("set mail_signature: %w", err)
	}
	return nil
}
