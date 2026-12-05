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

type MeterPointRepository struct {
	db      *pgxpool.Pool
	periods *MeterPointRegistrationPeriodRepository
}

type MeterPointSearchResult struct {
	ID              uuid.UUID
	Zaehlpunkt      string
	Energierichtung string
	MemberID        uuid.UUID
	MemberName      string
	Strasse         string
	Plz             string
	Ort             string
}

func NewMeterPointRepository(db *pgxpool.Pool) *MeterPointRepository {
	return &MeterPointRepository{db: db, periods: NewMeterPointRegistrationPeriodRepository(db)}
}

// ErrHandoverMissingRegistriertSeit is returned by Upsert when a Stammdaten row implies a
// Zählpunkt handover (Mitgliedswechsel) but carries no "Registriert seit" date to use as
// the old row's deregistration cutoff. Callers should surface this as a 400 to the admin
// rather than guessing a cutoff date.
var ErrHandoverMissingRegistriertSeit = errors.New("mitgliedswechsel erkannt, aber 'registriert seit' fehlt")

// HandoverInfo describes a Zählpunkt handover detected during a Stammdaten import: the
// Zählpunkt now belongs to a different member than the currently active row.
type HandoverInfo struct {
	Zaehlpunkt  string
	OldMemberID uuid.UUID
	NewMemberID uuid.UUID
	CutoffDate  time.Time
}

// Upsert inserts or updates a meter point from a Stammdaten import row.
//
//   - No active row yet for (eeg_id, zaehlpunkt) → plain insert (via Create).
//   - Active row belongs to the SAME member → update mutable attributes in place.
//     registriert_seit is deliberately NOT overwritten here (see UpdateRegistriertSeit
//     for the one correct way to change it) — a blank/stale date in a re-uploaded
//     Stammdaten sheet must not silently rewrite the activation date/registration
//     history for a member whose Zählpunkt didn't actually change hands.
//   - Active row belongs to a DIFFERENT member → Mitgliedswechsel / Zählpunkt handover
//     (see migration 070): the old row is closed (abgemeldet_am = the new row's
//     registriert_seit) and a brand-new row is created for the new member, instead of
//     blindly overwriting member_id on the same row — which would silently reattach all
//     of the old row's historical energy_readings to the new member and make the old
//     member's meter_points row (and history) disappear. Returns a non-nil *HandoverInfo
//     when a handover was performed, so the caller can surface it to the admin.
func (r *MeterPointRepository) Upsert(ctx context.Context, mp *domain.MeterPoint) (*HandoverInfo, error) {
	var existingID, existingMemberID uuid.UUID
	err := r.db.QueryRow(ctx,
		`SELECT id, member_id FROM meter_points WHERE eeg_id=$1 AND zaehlpunkt=$2 AND abgemeldet_am IS NULL`,
		mp.EegID, mp.Zaehlpunkt,
	).Scan(&existingID, &existingMemberID)

	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, r.Create(ctx, mp)

	case err != nil:
		return nil, fmt.Errorf("lookup existing meter point: %w", err)

	case existingMemberID == mp.MemberID:
		q := `UPDATE meter_points
		      SET energierichtung = $1, verteilungsmodell = $2, zugeteilte_menge_pct = $3, status = $4,
		          strasse = CASE WHEN $6::text = '' AND $7::text = '' AND $8::text = '' THEN strasse ELSE $6::text END,
		          plz     = CASE WHEN $6::text = '' AND $7::text = '' AND $8::text = '' THEN plz     ELSE $7::text END,
		          ort     = CASE WHEN $6::text = '' AND $7::text = '' AND $8::text = '' THEN ort     ELSE $8::text END,
		          umspannwerk = CASE WHEN $9::text = '' THEN umspannwerk ELSE $9::text END,
		          anlagenname = CASE WHEN $10::text = '' THEN anlagenname ELSE $10::text END
		      WHERE id = $5
		      RETURNING id, created_at`
		if err := r.db.QueryRow(ctx, q,
			mp.Energierichtung, mp.Verteilungsmodell, mp.ZugeteilteMenugePct, mp.Status, existingID,
			mp.Strasse, mp.Plz, mp.Ort, mp.Umspannwerk, mp.Anlagenname,
		).Scan(&mp.ID, &mp.CreatedAt); err != nil {
			return nil, fmt.Errorf("update meter point: %w", err)
		}
		if mp.RegistriertSeit != nil {
			if err := r.UpdateRegistriertSeit(ctx, mp.ID, mp.EegID, mp.Zaehlpunkt, *mp.RegistriertSeit, mp.ConsentID); err != nil {
				return nil, fmt.Errorf("update registriert_seit: %w", err)
			}
		}
		return nil, nil

	default:
		if mp.RegistriertSeit == nil {
			return nil, fmt.Errorf("zählpunkt %s: %w — bitte im Stammdaten-Sheet angeben", mp.Zaehlpunkt, ErrHandoverMissingRegistriertSeit)
		}
		cutoff := *mp.RegistriertSeit

		tx, err := r.db.Begin(ctx)
		if err != nil {
			return nil, fmt.Errorf("begin handover tx: %w", err)
		}
		defer tx.Rollback(ctx)

		if _, err := tx.Exec(ctx,
			`UPDATE meter_points SET abgemeldet_am = $1 WHERE id = $2`,
			cutoff.UTC().Truncate(24*time.Hour), existingID,
		); err != nil {
			return nil, fmt.Errorf("close old meter point: %w", err)
		}
		// Mirrors MeterPointRegistrationPeriodRepository.ClosePeriod, run against the same
		// tx (that repo's methods use the pool directly, not a tx) so the meter_points
		// close and the period close commit atomically together.
		if _, err := tx.Exec(ctx,
			`UPDATE meter_point_registration_periods
			 SET abgemeldet_am = $3, reason = $4, source = $5
			 WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL`,
			mp.EegID, mp.Zaehlpunkt, cutoff.UTC().Truncate(24*time.Hour), "stammdaten_handover", "import",
		); err != nil {
			return nil, fmt.Errorf("close registration period: %w", err)
		}

		insertQ := `INSERT INTO meter_points (member_id, eeg_id, zaehlpunkt, energierichtung, verteilungsmodell, zugeteilte_menge_pct, status, registriert_seit, generation_type, strasse, plz, ort, umspannwerk, anlagenname)
		            VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		            RETURNING id, created_at`
		if err := tx.QueryRow(ctx, insertQ,
			mp.MemberID, mp.EegID, mp.Zaehlpunkt, mp.Energierichtung,
			mp.Verteilungsmodell, mp.ZugeteilteMenugePct, mp.Status, mp.RegistriertSeit, mp.GenerationType,
			mp.Strasse, mp.Plz, mp.Ort, mp.Umspannwerk, mp.Anlagenname,
		).Scan(&mp.ID, &mp.CreatedAt); err != nil {
			return nil, fmt.Errorf("insert new meter point: %w", err)
		}
		// Mirrors MeterPointRegistrationPeriodRepository.OpenPeriod, run against the same tx.
		if _, err := tx.Exec(ctx,
			`INSERT INTO meter_point_registration_periods (eeg_id, zaehlpunkt, meter_point_id, registriert_seit, consent_id, source)
			 SELECT $1, $2, $3, $4, $5, $6
			 WHERE NOT EXISTS (
			   SELECT 1 FROM meter_point_registration_periods
			   WHERE eeg_id = $1 AND zaehlpunkt = $2 AND abgemeldet_am IS NULL
			 )`,
			mp.EegID, mp.Zaehlpunkt, mp.ID, cutoff.UTC().Truncate(24*time.Hour), mp.ConsentID, "import",
		); err != nil {
			return nil, fmt.Errorf("open registration period: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit handover tx: %w", err)
		}

		return &HandoverInfo{
			Zaehlpunkt:  mp.Zaehlpunkt,
			OldMemberID: existingMemberID,
			NewMemberID: mp.MemberID,
			CutoffDate:  cutoff,
		}, nil
	}
}

const selectMeterPoint = `id, member_id, eeg_id, zaehlpunkt, energierichtung, verteilungsmodell, zugeteilte_menge_pct, status, registriert_seit, abgemeldet_am, generation_type, gap_alert_sent_at, notes, strasse, plz, ort, umspannwerk, anlagenname, consent_id, created_at`

func scanMeterPoint(row interface{ Scan(...any) error }, mp *domain.MeterPoint) error {
	return row.Scan(
		&mp.ID, &mp.MemberID, &mp.EegID, &mp.Zaehlpunkt,
		&mp.Energierichtung, &mp.Verteilungsmodell, &mp.ZugeteilteMenugePct,
		&mp.Status, &mp.RegistriertSeit, &mp.AbgemeldetAm, &mp.GenerationType, &mp.GapAlertSentAt, &mp.Notes, &mp.Strasse, &mp.Plz, &mp.Ort, &mp.Umspannwerk, &mp.Anlagenname, &mp.ConsentID, &mp.CreatedAt,
	)
}

// MeterPointGap holds a meter point with additional gap-detection context.
type MeterPointGap struct {
	domain.MeterPoint
	MemberName    string     `json:"member_name"`
	LastReadingAt *time.Time `json:"last_reading_at,omitempty"` // nil = never had readings
}

const selectMeterPointMP = `mp.id, mp.member_id, mp.eeg_id, mp.zaehlpunkt, mp.energierichtung, mp.verteilungsmodell, mp.zugeteilte_menge_pct, mp.status, mp.registriert_seit, mp.abgemeldet_am, mp.generation_type, mp.gap_alert_sent_at, mp.notes, mp.strasse, mp.plz, mp.ort, mp.umspannwerk, mp.anlagenname, mp.consent_id, mp.created_at`

// GetMeterPointsWithGap returns active, registered meter points that have no readings
// within the last thresholdDays days and for which no gap alert has been sent yet — or, with
// reminderDays > 0, whose last alert is older than reminderDays (the gap is still open; one
// alert used to be all there ever was, and a single mail is easy to misread as a delivery
// delay). GapAlertSentAt tells the caller which is which (nil = new gap).
func (r *MeterPointRepository) GetMeterPointsWithGap(ctx context.Context, eegID uuid.UUID, thresholdDays, reminderDays int) ([]MeterPointGap, error) {
	q := `
		SELECT ` + selectMeterPointMP + `, TRIM(m.name1 || ' ' || m.name2) AS member_name,
		       (SELECT MAX(er.ts) FROM energy_readings er WHERE er.meter_point_id = mp.id) AS last_reading_at
		FROM meter_points mp
		JOIN members m ON m.id = mp.member_id
		WHERE m.eeg_id = $1
		  AND m.status = 'ACTIVE'
		  AND mp.registriert_seit IS NOT NULL
		  AND mp.abgemeldet_am IS NULL
		  AND (mp.gap_alert_sent_at IS NULL
		       OR ($3::int > 0 AND mp.gap_alert_sent_at < NOW() - ($3::int * INTERVAL '1 day')))
		  AND mp.registriert_seit < NOW() - ($2::int * INTERVAL '1 day')
		  AND (
		    NOT EXISTS (SELECT 1 FROM energy_readings er WHERE er.meter_point_id = mp.id)
		    OR (SELECT MAX(er.ts) FROM energy_readings er WHERE er.meter_point_id = mp.id)
		       < NOW() - ($2::int * INTERVAL '1 day')
		  )`
	rows, err := r.db.Query(ctx, q, eegID, thresholdDays, reminderDays)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var result []MeterPointGap
	for rows.Next() {
		var g MeterPointGap
		if err := rows.Scan(
			&g.ID, &g.MemberID, &g.EegID, &g.Zaehlpunkt,
			&g.Energierichtung, &g.Verteilungsmodell, &g.ZugeteilteMenugePct,
			&g.Status, &g.RegistriertSeit, &g.AbgemeldetAm, &g.GenerationType, &g.GapAlertSentAt, &g.Notes, &g.Strasse, &g.Plz, &g.Ort, &g.Umspannwerk, &g.Anlagenname, &g.ConsentID, &g.CreatedAt,
			&g.MemberName, &g.LastReadingAt,
		); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		result = append(result, g)
	}
	return result, rows.Err()
}

// ListCurrentGapAlerts returns meter points where gap_alert_sent_at IS NOT NULL for an EEG.
func (r *MeterPointRepository) ListCurrentGapAlerts(ctx context.Context, eegID uuid.UUID) ([]MeterPointGap, error) {
	q := `
		SELECT ` + selectMeterPointMP + `, TRIM(m.name1 || ' ' || m.name2) AS member_name,
		       (SELECT MAX(er.ts) FROM energy_readings er WHERE er.meter_point_id = mp.id) AS last_reading_at
		FROM meter_points mp
		JOIN members m ON m.id = mp.member_id
		WHERE m.eeg_id = $1
		  AND m.status = 'ACTIVE'
		  AND mp.registriert_seit IS NOT NULL
		  AND mp.abgemeldet_am IS NULL
		  AND mp.gap_alert_sent_at IS NOT NULL
		ORDER BY mp.gap_alert_sent_at DESC`
	rows, err := r.db.Query(ctx, q, eegID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var result []MeterPointGap
	for rows.Next() {
		var g MeterPointGap
		if err := rows.Scan(
			&g.ID, &g.MemberID, &g.EegID, &g.Zaehlpunkt,
			&g.Energierichtung, &g.Verteilungsmodell, &g.ZugeteilteMenugePct,
			&g.Status, &g.RegistriertSeit, &g.AbgemeldetAm, &g.GenerationType, &g.GapAlertSentAt, &g.Notes, &g.Strasse, &g.Plz, &g.Ort, &g.Umspannwerk, &g.Anlagenname, &g.ConsentID, &g.CreatedAt,
			&g.MemberName, &g.LastReadingAt,
		); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		result = append(result, g)
	}
	return result, rows.Err()
}

// SetGapAlertSent marks a meter point as having had a gap alert sent (sets gap_alert_sent_at = NOW()).
func (r *MeterPointRepository) SetGapAlertSent(ctx context.Context, meterPointID uuid.UUID) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET gap_alert_sent_at = NOW() WHERE id = $1`,
		meterPointID,
	)
	return err
}

// ResetGapAlertSent clears the gap_alert_sent_at on a single meter point.
func (r *MeterPointRepository) ResetGapAlertSent(ctx context.Context, meterPointID uuid.UUID) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET gap_alert_sent_at = NULL WHERE id = $1`,
		meterPointID,
	)
	return err
}

// GetDirectionMismatchNotifiedAt returns whether an OBIS-schema/Energierichtung mismatch
// alert has already been sent for this meter point (nil = not yet notified).
func (r *MeterPointRepository) GetDirectionMismatchNotifiedAt(ctx context.Context, meterPointID uuid.UUID) (*time.Time, error) {
	var t *time.Time
	err := r.db.QueryRow(ctx,
		`SELECT direction_mismatch_notified_at FROM meter_points WHERE id = $1`,
		meterPointID,
	).Scan(&t)
	return t, err
}

// SetDirectionMismatchNotified marks a meter point as having had a direction-mismatch alert sent.
func (r *MeterPointRepository) SetDirectionMismatchNotified(ctx context.Context, meterPointID uuid.UUID) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET direction_mismatch_notified_at = NOW() WHERE id = $1`,
		meterPointID,
	)
	return err
}

// ResetGapAlertIfReadingsRecent clears gap_alert_sent_at for meter points in an EEG
// that now have a reading within the last thresholdDays days.
func (r *MeterPointRepository) ResetGapAlertIfReadingsRecent(ctx context.Context, eegID uuid.UUID, thresholdDays int) error {
	_, err := r.db.Exec(ctx, `
		UPDATE meter_points mp
		SET gap_alert_sent_at = NULL
		FROM members m
		WHERE mp.member_id = m.id
		  AND m.eeg_id = $1
		  AND mp.gap_alert_sent_at IS NOT NULL
		  AND EXISTS (
		    SELECT 1 FROM energy_readings er
		    WHERE er.meter_point_id = mp.id
		      AND er.ts >= NOW() - ($2::int * INTERVAL '1 day')
		  )`,
		eegID, thresholdDays,
	)
	return err
}

// ClearGapAlertForInactivePoints clears gap_alert_sent_at for meter points that are no longer
// eligible for alerts: member is INACTIVE, meter point is abgemeldet, or registriert_seit IS NULL.
func (r *MeterPointRepository) ClearGapAlertForInactivePoints(ctx context.Context, eegID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `
		UPDATE meter_points mp
		SET gap_alert_sent_at = NULL
		FROM members m
		WHERE mp.member_id = m.id
		  AND m.eeg_id = $1
		  AND mp.gap_alert_sent_at IS NOT NULL
		  AND (m.status != 'ACTIVE' OR mp.abgemeldet_am IS NOT NULL OR mp.registriert_seit IS NULL)`,
		eegID,
	)
	return err
}

// UpdateRegistriertSeit sets the NB-confirmed activation date on a meter point and
// opens the corresponding registration period, or moves an already open one to the
// confirmed date (see MeterPointRegistrationPeriodRepository.ConfirmPeriod).
// Also clears abgemeldet_am: a freshly confirmed EC_REQ_ONL supersedes any prior
// deregistration on this row (e.g. re-registering after a Zählpunkt-Lieferantenwechsel) —
// otherwise the meter point would stay permanently excluded from billing eligibility
// and gap alerts, which key off abgemeldet_am IS NULL.
func (r *MeterPointRepository) UpdateRegistriertSeit(ctx context.Context, meterPointID, eegID uuid.UUID, zaehlpunkt string, date time.Time, consentID string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET registriert_seit = $1, abgemeldet_am = NULL WHERE id = $2`,
		date.UTC().Truncate(24*time.Hour), meterPointID,
	)
	if err != nil {
		return err
	}
	if err := r.periods.ConfirmPeriod(ctx, eegID, zaehlpunkt, meterPointID, date, consentID, "eda"); err != nil {
		return fmt.Errorf("confirm registration period: %w", err)
	}
	return nil
}

// UpdateConsentID stores the NB-assigned ConsentId (from ZUSTIMMUNG_ECON) on a meter point.
func (r *MeterPointRepository) UpdateConsentID(ctx context.Context, meterPointID uuid.UUID, consentID string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET consent_id = $1 WHERE id = $2`,
		consentID, meterPointID,
	)
	return err
}

// BackfillConsentIDs updates consent_id for meter points whose consent_id is currently
// empty, matching by zaehlpunkt. Used when a SENDEN_ECP (EC_PODLIST response) arrives
// containing the NB-assigned ConsentIds for all active meter points in the community.
// Only updates rows where consent_id = '' to avoid overwriting existing values.
// Returns the number of rows updated.
func (r *MeterPointRepository) BackfillConsentIDs(ctx context.Context, entries map[string]string) (int64, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	// Build CASE … END expression: UPDATE meter_points SET consent_id = CASE zaehlpunkt WHEN $1 THEN $2 … END
	// Simpler: loop individually — SENDEN_ECP responses are typically ≤ a few hundred entries.
	var total int64
	for zp, cid := range entries {
		if cid == "" {
			continue
		}
		tag, err := r.db.Exec(ctx,
			`UPDATE meter_points SET consent_id = $1 WHERE zaehlpunkt = $2 AND consent_id = ''`,
			cid, zp,
		)
		if err != nil {
			return total, fmt.Errorf("backfill consent_id for %s: %w", zp, err)
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

// UpdateAbgemeldetAm sets the NB-confirmed deregistration date on a meter point and
// closes the currently open registration period (see MeterPointRegistrationPeriodRepository).
func (r *MeterPointRepository) UpdateAbgemeldetAm(ctx context.Context, meterPointID, eegID uuid.UUID, zaehlpunkt string, date time.Time, reason, source string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET abgemeldet_am = $1 WHERE id = $2`,
		date.UTC().Truncate(24*time.Hour), meterPointID,
	)
	if err != nil {
		return err
	}
	if err := r.periods.ClosePeriod(ctx, eegID, zaehlpunkt, date, reason, source); err != nil {
		return fmt.Errorf("close registration period: %w", err)
	}
	return nil
}

// ClosePeriodManual closes the open registration period for a Zählpunkt from a manual
// admin edit (not an EDA confirmation).
func (r *MeterPointRepository) ClosePeriodManual(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, date time.Time, reason string) error {
	return r.periods.ClosePeriod(ctx, eegID, zaehlpunkt, date, reason, "manual")
}

// ReopenPeriodManual reopens the latest registration period for a Zählpunkt from a
// manual admin edit (clearing abgemeldet_am).
func (r *MeterPointRepository) ReopenPeriodManual(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) error {
	return r.periods.ReopenLatestPeriod(ctx, eegID, zaehlpunkt)
}

// SetPeriodStartManual moves the start (registriert_seit) of the currently open
// registration period after a manual date correction by an admin.
func (r *MeterPointRepository) SetPeriodStartManual(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, date time.Time) error {
	return r.periods.SetOpenPeriodStart(ctx, eegID, zaehlpunkt, date)
}

// ListRegistrationHistory returns the full Anmeldung/Abmeldung history for a Zählpunkt.
func (r *MeterPointRepository) ListRegistrationHistory(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) ([]domain.MeterPointRegistrationPeriod, error) {
	return r.periods.ListByZaehlpunkt(ctx, eegID, zaehlpunkt)
}

// ExistsByZaehlpunktInEEG returns true if an *active* (abgemeldet_am IS NULL) meter point
// with that Zählpunkt ID already exists in the EEG. Historical (deregistered) rows are
// ignored so that a Zählpunkt can be reused by a new member after the previous one left.
func (r *MeterPointRepository) ExistsByZaehlpunktInEEG(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) (bool, error) {
	var exists bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM meter_points WHERE eeg_id=$1 AND zaehlpunkt=$2 AND abgemeldet_am IS NULL)`,
		eegID, zaehlpunkt,
	).Scan(&exists)
	return exists, err
}

// GetByZaehlpunkt returns the active (abgemeldet_am IS NULL) meter point for the given
// Zählpunkt string. If a Zählpunkt has been recycled across members, older deregistered
// rows are ignored — only the currently active one is returned.
func (r *MeterPointRepository) GetByZaehlpunkt(ctx context.Context, zaehlpunkt string) (*domain.MeterPoint, error) {
	q := `SELECT ` + selectMeterPoint + ` FROM meter_points WHERE zaehlpunkt = $1 AND abgemeldet_am IS NULL`
	var mp domain.MeterPoint
	if err := scanMeterPoint(r.db.QueryRow(ctx, q, zaehlpunkt), &mp); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return &mp, nil
}

// GetByZaehlpunktAtTime returns the meter_points row that was active for the given
// Zählpunkt at the given timestamp — i.e. the row whose registriert_seit/abgemeldet_am
// window contains ts — not "whichever row is active right now". This is the correct
// resolver for attaching a historical energy reading to a Zählpunkt string, since a
// Zählpunkt can be recycled across members and readings can arrive out of order
// (late/backfilled EDA messages, XLSX imports spanning a handover). Returns an error
// (no rows) if no row's window covers ts — callers should skip that single reading
// rather than guess, since a "nearest row" fallback would reintroduce misattribution.
//
// registriert_seit/abgemeldet_am are Vienna-local calendar dates (same convention as
// MissingIntervals/MissingIntervalDetails), so the DATE→timestamptz conversion must use
// timezone('Europe/Vienna', ...), not a naive UTC cast — otherwise every reading in the
// first ~1-2 hours of a Vienna day (which falls on the previous UTC calendar day) would
// be excluded from its own registration window and silently dropped.
//
// abgemeldet_am is treated as an INCLUSIVE last active day — symmetric with
// registriert_seit being an inclusive first active day — so readings dated on the
// deregistration day itself still attach to this row. The Netzbetreiber keeps
// delivering real CR_MSG data for that day (confirmed empirically: e-steiermark
// returned quality-L1 data for a Zählpunkt's abgemeldet_am date), so an exclusive
// boundary here silently dropped an entire day of otherwise-good readings.
func (r *MeterPointRepository) GetByZaehlpunktAtTime(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, ts time.Time) (*domain.MeterPoint, error) {
	q := `SELECT ` + selectMeterPoint + `
	      FROM meter_points
	      WHERE eeg_id = $1 AND zaehlpunkt = $2
	        AND registriert_seit IS NOT NULL
	        AND timezone('Europe/Vienna', registriert_seit::timestamp) <= $3
	        AND (abgemeldet_am IS NULL OR timezone('Europe/Vienna', (abgemeldet_am + 1)::timestamp) > $3)
	      ORDER BY registriert_seit DESC
	      LIMIT 1`
	var mp domain.MeterPoint
	if err := scanMeterPoint(r.db.QueryRow(ctx, q, eegID, zaehlpunkt, ts), &mp); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return &mp, nil
}

// GetLatestByZaehlpunktInEEG returns the most recently created meter point row for a
// Zählpunkt within an EEG, regardless of abgemeldet_am. Used to link an outbound
// EC_REQ_ONL to the right row when re-registering a Zählpunkt that is currently
// deregistered (e.g. after a Zählpunkt-Lieferantenwechsel) — GetByZaehlpunkt would
// find nothing in that case since it only matches active rows.
func (r *MeterPointRepository) GetLatestByZaehlpunktInEEG(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) (*domain.MeterPoint, error) {
	q := `SELECT ` + selectMeterPoint + ` FROM meter_points WHERE eeg_id = $1 AND zaehlpunkt = $2 ORDER BY created_at DESC LIMIT 1`
	var mp domain.MeterPoint
	if err := scanMeterPoint(r.db.QueryRow(ctx, q, eegID, zaehlpunkt), &mp); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return &mp, nil
}

func (r *MeterPointRepository) ListByEeg(ctx context.Context, eegID uuid.UUID) ([]domain.MeterPoint, error) {
	q := `SELECT ` + selectMeterPoint + ` FROM meter_points WHERE eeg_id = $1`
	rows, err := r.db.Query(ctx, q, eegID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var mps []domain.MeterPoint
	for rows.Next() {
		var mp domain.MeterPoint
		if err := scanMeterPoint(rows, &mp); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		mps = append(mps, mp)
	}
	return mps, rows.Err()
}

func (r *MeterPointRepository) GetByID(ctx context.Context, id uuid.UUID) (*domain.MeterPoint, error) {
	q := `SELECT ` + selectMeterPoint + ` FROM meter_points WHERE id = $1`
	var mp domain.MeterPoint
	if err := scanMeterPoint(r.db.QueryRow(ctx, q, id), &mp); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return &mp, nil
}

func (r *MeterPointRepository) Create(ctx context.Context, mp *domain.MeterPoint) error {
	q := `INSERT INTO meter_points (member_id, eeg_id, zaehlpunkt, energierichtung, verteilungsmodell, zugeteilte_menge_pct, status, registriert_seit, generation_type, strasse, plz, ort, umspannwerk, anlagenname)
	      VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	      RETURNING id, created_at`
	if err := r.db.QueryRow(ctx, q,
		mp.MemberID, mp.EegID, mp.Zaehlpunkt, mp.Energierichtung,
		mp.Verteilungsmodell, mp.ZugeteilteMenugePct, mp.Status, mp.RegistriertSeit, mp.GenerationType,
		mp.Strasse, mp.Plz, mp.Ort, mp.Umspannwerk, mp.Anlagenname,
	).Scan(&mp.ID, &mp.CreatedAt); err != nil {
		return err
	}
	if mp.RegistriertSeit != nil {
		if err := r.periods.OpenPeriod(ctx, mp.EegID, mp.Zaehlpunkt, mp.ID, *mp.RegistriertSeit, mp.ConsentID, "eda"); err != nil {
			return fmt.Errorf("open registration period: %w", err)
		}
	}
	return nil
}

// UpdateAnlagenname sets only the name of a meter point (member self-service in
// the portal). The caller must have checked that the meter point belongs to the member.
func (r *MeterPointRepository) UpdateAnlagenname(ctx context.Context, id uuid.UUID, anlagenname string) error {
	if _, err := r.db.Exec(ctx, `UPDATE meter_points SET anlagenname = $2 WHERE id = $1`, id, anlagenname); err != nil {
		return fmt.Errorf("update anlagenname: %w", err)
	}
	return nil
}

func (r *MeterPointRepository) Update(ctx context.Context, mp *domain.MeterPoint) error {
	q := `UPDATE meter_points SET
	        energierichtung=$1, verteilungsmodell=$2, zugeteilte_menge_pct=$3, status=$4, generation_type=$5, notes=$6, abgemeldet_am=$7, strasse=$8, plz=$9, ort=$10, registriert_seit=$11, umspannwerk=$12, anlagenname=$13
	      WHERE id=$14`
	_, err := r.db.Exec(ctx, q,
		mp.Energierichtung, mp.Verteilungsmodell, mp.ZugeteilteMenugePct, mp.Status, mp.GenerationType, mp.Notes, mp.AbgemeldetAm,
		mp.Strasse, mp.Plz, mp.Ort, mp.RegistriertSeit, mp.Umspannwerk, mp.Anlagenname, mp.ID,
	)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	return nil
}

// Delete removes a meter point together with its registration periods. The FK on
// meter_point_registration_periods only sets meter_point_id to NULL; an open period
// would then stay behind without a row, block the one-open-period index for this
// Zählpunkt and keep a later re-registration from getting its own period. Its energy
// readings are deleted by cascade anyway, so the periods carry no history worth keeping.
func (r *MeterPointRepository) Delete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `DELETE FROM meter_point_registration_periods WHERE meter_point_id = $1`, id); err != nil {
		return fmt.Errorf("delete registration periods: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM meter_points WHERE id=$1`, id); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	return tx.Commit(ctx)
}

func (r *MeterPointRepository) ListByMember(ctx context.Context, memberID uuid.UUID) ([]domain.MeterPoint, error) {
	q := `SELECT ` + selectMeterPoint + ` FROM meter_points WHERE member_id = $1`
	rows, err := r.db.Query(ctx, q, memberID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var mps []domain.MeterPoint
	for rows.Next() {
		var mp domain.MeterPoint
		if err := scanMeterPoint(rows, &mp); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		mps = append(mps, mp)
	}
	return mps, rows.Err()
}

// CountActiveByMember returns the number of active (not deregistered) meter points for a member.
// Used to compute the per-Zählpunkt fee during billing.
func (r *MeterPointRepository) CountActiveByMember(ctx context.Context, memberID uuid.UUID) (int, error) {
	var count int
	err := r.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM meter_points WHERE member_id = $1 AND abgemeldet_am IS NULL`,
		memberID).Scan(&count)
	return count, err
}

func (r *MeterPointRepository) SearchByEeg(ctx context.Context, eegID uuid.UUID, query string, limit int) ([]MeterPointSearchResult, error) {
	q := `SELECT mp.id, mp.zaehlpunkt, mp.energierichtung, m.id, TRIM(m.name1 || ' ' || m.name2), mp.strasse, mp.plz, mp.ort
	      FROM meter_points mp
	      JOIN members m ON m.id = mp.member_id
	      WHERE mp.eeg_id = $1
	        AND (mp.zaehlpunkt ILIKE $2 OR mp.strasse ILIKE $2 OR mp.plz ILIKE $2 OR mp.ort ILIKE $2)
	      ORDER BY mp.zaehlpunkt
	      LIMIT $3`
	rows, err := r.db.Query(ctx, q, eegID, "%"+query+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var results []MeterPointSearchResult
	for rows.Next() {
		var res MeterPointSearchResult
		if err := rows.Scan(&res.ID, &res.Zaehlpunkt, &res.Energierichtung, &res.MemberID, &res.MemberName, &res.Strasse, &res.Plz, &res.Ort); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		results = append(results, res)
	}
	return results, rows.Err()
}

// MeterPointEDAStatus holds the latest EDA Anmeldung/Abmeldung process status for a meter point.
type MeterPointEDAStatus struct {
	AnmeldungStatus     *string    // latest EC_REQ_ONL status; nil = no process
	AbmeldungStatus     *string    // latest CM_REV_SP status; nil = no process
	ParticipationFactor *float64   // from confirmed/latest EC_REQ_ONL; nil = unknown
	FactorValidFrom     *time.Time // valid_from of the process that set ParticipationFactor
}

// GetEDAStatusByMeterPoints returns the latest EC_REQ_ONL and CM_REV_SP
// status for each of the provided meter point IDs. Keys missing from the result
// map have no EDA processes on record.
// For EC_REQ_ONL the confirmed process is preferred over rejected/pending ones
// so that the participation factor reflects the active registration.
func (r *MeterPointRepository) GetEDAStatusByMeterPoints(ctx context.Context, mpIDs []uuid.UUID) (map[uuid.UUID]MeterPointEDAStatus, error) {
	if len(mpIDs) == 0 {
		return map[uuid.UUID]MeterPointEDAStatus{}, nil
	}
	q := `
		SELECT DISTINCT ON (meter_point_id, process_type)
		  meter_point_id, process_type, status, participation_factor, valid_from
		FROM eda_processes
		WHERE meter_point_id = ANY($1)
		  AND process_type IN ('EC_REQ_ONL', 'CM_REV_SP')
		ORDER BY meter_point_id, process_type,
		  CASE status WHEN 'confirmed' THEN 0 WHEN 'first_confirmed' THEN 1 ELSE 2 END,
		  initiated_at DESC`
	rows, err := r.db.Query(ctx, q, mpIDs)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	result := make(map[uuid.UUID]MeterPointEDAStatus)
	for rows.Next() {
		var mpID uuid.UUID
		var processType, status string
		var factor *float64
		var validFrom *time.Time
		if err := rows.Scan(&mpID, &processType, &status, &factor, &validFrom); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		s := result[mpID]
		switch processType {
		case "EC_REQ_ONL":
			s.AnmeldungStatus = &status
			s.ParticipationFactor = factor
			s.FactorValidFrom = validFrom
		case "CM_REV_SP":
			s.AbmeldungStatus = &status
		}
		result[mpID] = s
	}
	return result, rows.Err()
}

// AddImportNote ergänzt die Notiz eines Zählpunkts um einen Text aus dem Stammdaten-Import
// (z. B. Zählernummer aus eegfaktura). Eine vorhandene Notiz bleibt erhalten; steht der Text
// schon darin, ändert sich nichts – ein erneuter Import verdoppelt ihn also nicht.
func (r *MeterPointRepository) AddImportNote(ctx context.Context, id uuid.UUID, note string) error {
	if note == "" {
		return nil
	}
	_, err := r.db.Exec(ctx,
		`UPDATE meter_points SET notes = CASE
		   WHEN notes = '' THEN $2
		   WHEN strpos(notes, $2) > 0 THEN notes
		   ELSE notes || E'\n' || $2 END
		 WHERE id = $1`, id, note)
	if err != nil {
		return fmt.Errorf("add import note: %w", err)
	}
	return nil
}
