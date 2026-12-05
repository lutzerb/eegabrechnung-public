package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// ParticipationRepository manages EEG meter point participation records.
type ParticipationRepository struct {
	db *pgxpool.Pool
}

func NewParticipationRepository(db *pgxpool.Pool) *ParticipationRepository {
	return &ParticipationRepository{db: db}
}

// ListByEEG returns all participation records for a given EEG.
func (r *ParticipationRepository) ListByEEG(ctx context.Context, eegID uuid.UUID) ([]domain.EEGMeterParticipation, error) {
	q := `SELECT id, eeg_id, meter_point_id, participation_factor, share_type, valid_from, valid_until, notes, created_at
		  FROM eeg_meter_participations
		  WHERE eeg_id = $1
		  ORDER BY valid_from DESC`
	rows, err := r.db.Query(ctx, q, eegID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	var list []domain.EEGMeterParticipation
	for rows.Next() {
		var p domain.EEGMeterParticipation
		if err := rows.Scan(&p.ID, &p.EegID, &p.MeterPointID, &p.ParticipationFactor,
			&p.ShareType, &p.ValidFrom, &p.ValidUntil, &p.Notes, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// ListByMeterPoint returns all participation records for a given meter point of the given EEG.
// Scoped by eeg_id so a meter point ID from another EEG/organization yields an empty list.
func (r *ParticipationRepository) ListByMeterPoint(ctx context.Context, eegID, meterPointID uuid.UUID) ([]domain.EEGMeterParticipation, error) {
	q := `SELECT id, eeg_id, meter_point_id, participation_factor, share_type, valid_from, valid_until, notes, created_at
		  FROM eeg_meter_participations
		  WHERE meter_point_id = $1
		  ORDER BY valid_from DESC`
	rows, err := r.db.Query(ctx, q, meterPointID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	var list []domain.EEGMeterParticipation
	for rows.Next() {
		var p domain.EEGMeterParticipation
		if err := rows.Scan(&p.ID, &p.EegID, &p.MeterPointID, &p.ParticipationFactor,
			&p.ShareType, &p.ValidFrom, &p.ValidUntil, &p.Notes, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// GetActiveForPeriod returns the active participation record for (eegID, meterPointID)
// at a given date (used during billing to look up the factor).
func (r *ParticipationRepository) GetActiveForPeriod(ctx context.Context, eegID, meterPointID uuid.UUID, at time.Time) (*domain.EEGMeterParticipation, error) {
	q := `SELECT id, eeg_id, meter_point_id, participation_factor, share_type, valid_from, valid_until, notes, created_at
		  FROM eeg_meter_participations
		  WHERE eeg_id = $1
		    AND meter_point_id = $2
		    AND valid_from <= $3
		    AND (valid_until IS NULL OR valid_until >= $3)
		  ORDER BY valid_from DESC
		  LIMIT 1`
	var p domain.EEGMeterParticipation
	err := r.db.QueryRow(ctx, q, eegID, meterPointID, at).Scan(
		&p.ID, &p.EegID, &p.MeterPointID, &p.ParticipationFactor,
		&p.ShareType, &p.ValidFrom, &p.ValidUntil, &p.Notes, &p.CreatedAt,
	)
	if err != nil {
		return nil, err // pgx.ErrNoRows if not found
	}
	return &p, nil
}

// Create inserts a new participation record. The meter point must belong to p.EegID,
// otherwise ErrMeterPointNotInEEG is returned (no cross-tenant links).
func (r *ParticipationRepository) Create(ctx context.Context, p *domain.EEGMeterParticipation) error {
	q := `INSERT INTO eeg_meter_participations
		  (eeg_id, meter_point_id, participation_factor, share_type, valid_from, valid_until, notes)
		  SELECT $1, $2, $3, $4, $5, $6, $7
		  WHERE EXISTS (SELECT 1 FROM meter_points WHERE id = $2 AND eeg_id = $1)
		  RETURNING id, created_at`
	err := r.db.QueryRow(ctx, q,
		p.EegID, p.MeterPointID, p.ParticipationFactor, p.ShareType,
		p.ValidFrom, p.ValidUntil, p.Notes,
	).Scan(&p.ID, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMeterPointNotInEEG
	}
	return err
}

// Update modifies an existing participation record.
func (r *ParticipationRepository) Update(ctx context.Context, p *domain.EEGMeterParticipation) error {
	q := `UPDATE eeg_meter_participations
		  SET participation_factor=$1, share_type=$2, valid_from=$3, valid_until=$4, notes=$5
		  WHERE id=$6 AND eeg_id=$7`
	cmd, err := r.db.Exec(ctx, q,
		p.ParticipationFactor, p.ShareType, p.ValidFrom, p.ValidUntil, p.Notes, p.ID, p.EegID,
	)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return fmt.Errorf("participation record not found")
	}
	return nil
}

// Delete removes a participation record by ID, scoped to the EEG.
// Returns an error if no record of that EEG matches.
func (r *ParticipationRepository) Delete(ctx context.Context, eegID, id uuid.UUID) error {
	cmd, err := r.db.Exec(ctx, `DELETE FROM eeg_meter_participations WHERE id=$1 AND eeg_id=$2`, id, eegID)
	if err != nil {
		return err
	}
	if cmd.RowsAffected() == 0 {
		return fmt.Errorf("participation record not found")
	}
	return nil
}

// UpsertFactor sets the open-ended participation factor for a meter point in an EEG,
// keeping the history:
//   - no open record: a new one is inserted
//   - same factor and share type, already valid at validFrom: nothing changes
//   - different values from a later day: the open record ends the day before, a new one starts
//   - validFrom not after the open record's start: correction, the open record is updated
//
// Earlier records reaching into the new period are shortened. validFrom counts as a Vienna
// calendar day. Callers decide shareType/validFrom:
//   - EC_PRTFACT_CHG confirmation (worker.go): the date requested in the process
//   - EC_PODLIST reconciliation: the NB's own DateFrom/DateActivate
func (r *ParticipationRepository) UpsertFactor(ctx context.Context, eegID, meterPointID uuid.UUID, factor float64, shareType string, validFrom time.Time, notes string) error {
	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		loc = time.UTC
	}
	day := validFrom.In(loc).Format("2006-01-02")

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)

	var openID uuid.UUID
	var openFrom string
	var same bool
	err = tx.QueryRow(ctx, `
		SELECT id, to_char(valid_from, 'YYYY-MM-DD'), participation_factor = $3::numeric AND share_type = $4
		FROM eeg_meter_participations
		WHERE eeg_id = $1 AND meter_point_id = $2 AND valid_until IS NULL
		ORDER BY valid_from DESC LIMIT 1
		FOR UPDATE`, eegID, meterPointID, factor, shareType).Scan(&openID, &openFrom, &same)
	hasOpen := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("lookup open record: %w", err)
	}
	if hasOpen && same && openFrom <= day {
		return nil
	}

	// End every earlier record that reaches into the new period (including the open one).
	if _, err := tx.Exec(ctx, `
		UPDATE eeg_meter_participations
		SET valid_until = $3::date - 1
		WHERE eeg_id = $1 AND meter_point_id = $2 AND valid_from < $3::date
		  AND (valid_until IS NULL OR valid_until >= $3::date)`, eegID, meterPointID, day); err != nil {
		return fmt.Errorf("end earlier records: %w", err)
	}

	if hasOpen && openFrom >= day {
		_, err = tx.Exec(ctx, `
			UPDATE eeg_meter_participations
			SET participation_factor = $2, share_type = $3, valid_from = $4::date, notes = $5
			WHERE id = $1`, openID, factor, shareType, day, notes)
	} else {
		_, err = tx.Exec(ctx, `
			INSERT INTO eeg_meter_participations (eeg_id, meter_point_id, participation_factor, share_type, valid_from, notes)
			VALUES ($1, $2, $3, $4, $5::date, $6)`, eegID, meterPointID, factor, shareType, day, notes)
	}
	if err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	return tx.Commit(ctx)
}

// InsertImportedFactor records a factor taken over by the Stammdaten import, only when the
// meter point has no participation record in this EEG yet (never overwrites).
func (r *ParticipationRepository) InsertImportedFactor(ctx context.Context, eegID, meterPointID uuid.UUID, factor float64, shareType string, validFrom time.Time) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO eeg_meter_participations (eeg_id, meter_point_id, participation_factor, share_type, valid_from, notes)
		SELECT $1, $2, $3, $4, $5::date, 'Stammdaten-Import (eegfaktura)'
		WHERE NOT EXISTS (SELECT 1 FROM eeg_meter_participations WHERE eeg_id = $1 AND meter_point_id = $2)`,
		eegID, meterPointID, factor, shareType, validFrom.Format("2006-01-02"))
	return err
}

// UpsertReconciledFactor is a thin wrapper around UpsertFactor for the EC_PODLIST
// ("Zählpunktliste") reconciliation feature, fixing the provenance note in one place.
func (r *ParticipationRepository) UpsertReconciledFactor(ctx context.Context, eegID, meterPointID uuid.UUID, factor float64, shareType string, validFrom time.Time) error {
	return r.UpsertFactor(ctx, eegID, meterPointID, factor, shareType, validFrom, "EDA EC_PODLIST Abgleich")
}

// GetCurrentFactorsByEEG returns a map of meter_point_id → current participation_factor
// for all meter points in the given EEG that have an active participation record today.
func (r *ParticipationRepository) GetCurrentFactorsByEEG(ctx context.Context, eegID uuid.UUID) (map[uuid.UUID]float64, error) {
	q := `SELECT DISTINCT ON (meter_point_id) meter_point_id, participation_factor
	      FROM eeg_meter_participations
	      WHERE eeg_id = $1
	        AND valid_from <= CURRENT_DATE
	        AND (valid_until IS NULL OR valid_until >= CURRENT_DATE)
	      ORDER BY meter_point_id, valid_from DESC`
	rows, err := r.db.Query(ctx, q, eegID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	out := make(map[uuid.UUID]float64)
	for rows.Next() {
		var mpID uuid.UUID
		var factor float64
		if err := rows.Scan(&mpID, &factor); err != nil {
			return nil, err
		}
		out[mpID] = factor
	}
	return out, rows.Err()
}
