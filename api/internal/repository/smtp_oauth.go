package repository

// SMTP-OAuth-Einstellungen (Microsoft 365) einer EEG. Gelesen werden sie mit dem EEG-Scan
// in eeg.go; geschrieben wird getrennt, damit das große EEG-Update unberührt bleibt.

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// SetSMTPOAuth stores the SMTP auth mode and the app registration data.
// clientSecret nil = keep the stored secret; "" = delete it.
// expiresAt nil = no expiry date known.
func (r *EEGRepository) SetSMTPOAuth(ctx context.Context, eegID uuid.UUID, mode, tenantID, clientID string, clientSecret *string, expiresAt *time.Time) error {
	if clientSecret == nil {
		_, err := r.db.Exec(ctx, `UPDATE eegs SET smtp_auth_mode=$2, smtp_oauth_tenant_id=$3, smtp_oauth_client_id=$4,
			smtp_oauth_secret_expires_at=$5 WHERE id=$1`, eegID, mode, tenantID, clientID, expiresAt)
		if err != nil {
			return fmt.Errorf("set smtp oauth: %w", err)
		}
		return nil
	}
	enc, err := r.encrypt(*clientSecret)
	if err != nil {
		return fmt.Errorf("encrypt smtp oauth secret: %w", err)
	}
	if *clientSecret != "" && enc == "" {
		return fmt.Errorf("encrypt smtp oauth secret: no encryption key configured")
	}
	_, err = r.db.Exec(ctx, `UPDATE eegs SET smtp_auth_mode=$2, smtp_oauth_tenant_id=$3, smtp_oauth_client_id=$4,
		smtp_oauth_client_secret_enc=$5, smtp_oauth_secret_expires_at=$6 WHERE id=$1`,
		eegID, mode, tenantID, clientID, enc, expiresAt)
	if err != nil {
		return fmt.Errorf("set smtp oauth: %w", err)
	}
	return nil
}
