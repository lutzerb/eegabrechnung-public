package repository

// Übertragungsweg der EDA-Nachrichten einer EEG (eegs.eda_transport), außerhalb des
// großen EEG-Scans in eeg.go.

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// EDA transport values of eegs.eda_transport.
const (
	EdaTransportMail   = "MAIL"
	EdaTransportPonton = "PONTON"
)

// EdaTransport returns the EEG's EDA transport (MAIL or PONTON).
func (r *EEGRepository) EdaTransport(ctx context.Context, eegID uuid.UUID) (string, error) {
	var v string
	if err := r.db.QueryRow(ctx, `SELECT eda_transport FROM eegs WHERE id = $1`, eegID).Scan(&v); err != nil {
		return "", fmt.Errorf("get eda_transport: %w", err)
	}
	return v, nil
}

// SetEdaTransport stores the EEG's EDA transport.
func (r *EEGRepository) SetEdaTransport(ctx context.Context, eegID uuid.UUID, v string) error {
	if v != EdaTransportMail && v != EdaTransportPonton {
		return fmt.Errorf("invalid eda_transport %q", v)
	}
	if _, err := r.db.Exec(ctx, `UPDATE eegs SET eda_transport = $2 WHERE id = $1`, eegID, v); err != nil {
		return fmt.Errorf("set eda_transport: %w", err)
	}
	return nil
}

// PontonMarktpartnerIDs returns the Marktpartner-IDs of all EEGs that send/receive
// over Ponton (used to route inbound documents of the shared Messenger).
func (r *EEGRepository) PontonMarktpartnerIDs(ctx context.Context) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT DISTINCT upper(eda_marktpartner_id) FROM eegs WHERE eda_transport = 'PONTON' AND eda_marktpartner_id <> ''`)
	if err != nil {
		return nil, fmt.Errorf("list ponton marktpartner ids: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
