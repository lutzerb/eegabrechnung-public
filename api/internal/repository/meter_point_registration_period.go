package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// MeterPointRegistrationPeriodRepository tracks the full Anmeldung/Abmeldung history
// for a Zählpunkt, keyed by (eeg_id, zaehlpunkt) so history survives Zählpunkt
// recycling (a new meter_points row for a new member) as well as re-registration of
// the same row.
type MeterPointRegistrationPeriodRepository struct {
	db *pgxpool.Pool
}

func NewMeterPointRegistrationPeriodRepository(db *pgxpool.Pool) *MeterPointRegistrationPeriodRepository {
	return &MeterPointRegistrationPeriodRepository{db: db}
}

// OpenPeriod inserts a new open registration period, unless one is already open for
// this Zählpunkt (idempotent — tolerates replayed/duplicate confirmations).
func (r *MeterPointRegistrationPeriodRepository) OpenPeriod(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, meterPointID uuid.UUID, registriertSeit time.Time, consentID, source string) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO meter_point_registration_periods (eeg_id, zaehlpunkt, meter_point_id, registriert_seit, consent_id, source)
		 SELECT $1, $2, $3, $4, $5, $6
		 WHERE NOT EXISTS (
		   SELECT 1 FROM meter_point_registration_periods
		   WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL
		 )`,
		eegID, zaehlpunkt, meterPointID, registriertSeit.UTC().Truncate(24*time.Hour), consentID, source,
	)
	if err != nil {
		return fmt.Errorf("open registration period: %w", err)
	}
	return nil
}

// ConfirmPeriod verbucht die vom Netzbetreiber bestätigte Anmeldung eines Zählpunkts.
// Ist schon ein Zeitraum offen, der zu dieser Zählpunkt-Zeile gehört oder verwaist ist
// (meter_point_id NULL, z. B. nach Löschen und Neuanlegen des Zählpunkts), wird er auf
// das bestätigte Datum gezogen und an die Zeile gehängt — OpenPeriod allein ließe ihn
// mit dem alten Beginn stehen. Ein noch offener Zeitraum einer anderen, früheren Zeile
// wird zum bestätigten Datum geschlossen, danach wird ein neuer eröffnet.
func (r *MeterPointRegistrationPeriodRepository) ConfirmPeriod(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, meterPointID uuid.UUID, registriertSeit time.Time, consentID, source string) error {
	day := registriertSeit.UTC().Truncate(24 * time.Hour)
	tag, err := r.db.Exec(ctx,
		`UPDATE meter_point_registration_periods
		 SET registriert_seit = $4,
		     meter_point_id   = $3,
		     consent_id       = COALESCE(NULLIF($5::text, ''), consent_id)
		 WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL
		   AND (meter_point_id IS NULL OR meter_point_id = $3)`,
		eegID, zaehlpunkt, meterPointID, day, consentID,
	)
	if err != nil {
		return fmt.Errorf("confirm registration period: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	if _, err := r.db.Exec(ctx,
		`UPDATE meter_point_registration_periods
		 SET abgemeldet_am = $3, reason = 'abgeloest', source = $4
		 WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL
		   AND registriert_seit < $3`,
		eegID, zaehlpunkt, day, source,
	); err != nil {
		return fmt.Errorf("close superseded registration period: %w", err)
	}
	return r.OpenPeriod(ctx, eegID, zaehlpunkt, meterPointID, registriertSeit, consentID, source)
}

// ClosePeriod closes whichever period is currently open for this Zählpunkt. No-op if
// none is open.
func (r *MeterPointRegistrationPeriodRepository) ClosePeriod(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, abgemeldetAm time.Time, reason, source string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_point_registration_periods
		 SET abgemeldet_am = $3, reason = $4, source = $5
		 WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL`,
		eegID, zaehlpunkt, abgemeldetAm.UTC().Truncate(24*time.Hour), reason, source,
	)
	if err != nil {
		return fmt.Errorf("close registration period: %w", err)
	}
	return nil
}

// ReopenLatestPeriod clears abgemeldet_am on the most recent period for this
// Zählpunkt. Used by the manual "Datum löschen" admin action.
func (r *MeterPointRegistrationPeriodRepository) ReopenLatestPeriod(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_point_registration_periods
		 SET abgemeldet_am = NULL, reason = ''
		 WHERE id = (
		   SELECT id FROM meter_point_registration_periods
		   WHERE eeg_id = $1 AND zaehlpunkt = $2
		   ORDER BY registriert_seit DESC, created_at DESC
		   LIMIT 1
		 )`,
		eegID, zaehlpunkt,
	)
	if err != nil {
		return fmt.Errorf("reopen registration period: %w", err)
	}
	return nil
}

// SetOpenPeriodStart updates registriert_seit (period start) of the currently open
// period of a Zählpunkt. No-op when none is open. Used for manual date corrections.
func (r *MeterPointRegistrationPeriodRepository) SetOpenPeriodStart(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, date time.Time) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_point_registration_periods
		 SET registriert_seit = $3
		 WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL`,
		eegID, zaehlpunkt, date.UTC().Truncate(24*time.Hour),
	)
	if err != nil {
		return fmt.Errorf("update open registration period start: %w", err)
	}
	return nil
}

// ListByZaehlpunkt returns all registration periods for a Zählpunkt, oldest first.
func (r *MeterPointRegistrationPeriodRepository) ListByZaehlpunkt(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) ([]domain.MeterPointRegistrationPeriod, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, eeg_id, zaehlpunkt, meter_point_id, registriert_seit, abgemeldet_am, consent_id, source, reason, created_at
		 FROM meter_point_registration_periods
		 WHERE eeg_id = $1 AND zaehlpunkt = $2
		 ORDER BY registriert_seit ASC`,
		eegID, zaehlpunkt,
	)
	if err != nil {
		return nil, fmt.Errorf("query registration periods: %w", err)
	}
	defer rows.Close()

	var periods []domain.MeterPointRegistrationPeriod
	for rows.Next() {
		var p domain.MeterPointRegistrationPeriod
		if err := rows.Scan(&p.ID, &p.EegID, &p.Zaehlpunkt, &p.MeterPointID, &p.RegistriertSeit, &p.AbgemeldetAm, &p.ConsentID, &p.Source, &p.Reason, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan registration period: %w", err)
		}
		periods = append(periods, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return periods, nil
}
