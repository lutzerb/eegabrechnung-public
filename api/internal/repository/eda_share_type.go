package repository

// ECType/ShareType override of an EEG (eegs.eda_share_type), outside the big EEG scan.

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// EdaShareType returns the stored override ("" = derived from gemeinschaft_typ).
func (r *EEGRepository) EdaShareType(ctx context.Context, eegID uuid.UUID) (string, error) {
	var v string
	if err := r.db.QueryRow(ctx, `SELECT eda_share_type FROM eegs WHERE id = $1`, eegID).Scan(&v); err != nil {
		return "", fmt.Errorf("get eda_share_type: %w", err)
	}
	return v, nil
}

// SetEdaShareType stores the override ("" = automatic).
func (r *EEGRepository) SetEdaShareType(ctx context.Context, eegID uuid.UUID, v string) error {
	if _, err := r.db.Exec(ctx, `UPDATE eegs SET eda_share_type = $2 WHERE id = $1`, eegID, v); err != nil {
		return fmt.Errorf("set eda_share_type: %w", err)
	}
	return nil
}

// ResolveShareType is the ECType/ShareType to declare for eeg. On a read error it
// falls back to the type-derived value so an EDA message is never held back by it.
func (r *EEGRepository) ResolveShareType(ctx context.Context, eeg *domain.EEG) string {
	override, err := r.EdaShareType(ctx, eeg.ID)
	if err != nil {
		slog.Warn("eda share type: using type-derived value", "eeg_id", eeg.ID, "error", err)
	}
	return domain.ShareTypeFor(eeg.GemeinschaftTyp, override)
}
