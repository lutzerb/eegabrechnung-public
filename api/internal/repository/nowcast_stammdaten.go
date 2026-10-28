package repository

// Now-Cast-Stammdaten: Wetterstandort der EEG (eegs.wetter_lat/_lon) und
// Anlagendaten je Zählpunkt (meter_points.pv_kwp/speicher_kwh). Bewusst außerhalb
// der großen EEG- und Zählpunkt-Scans, wie eda_share_type.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// ErrMeterPointNotInEEG: der Zählpunkt gehört nicht (oder nicht mehr) zu dieser EEG.
var ErrMeterPointNotInEEG = errors.New("meter point not found in this EEG")

// NowcastStandort liefert den Wetterstandort der EEG.
func (r *EEGRepository) NowcastStandort(ctx context.Context, eegID uuid.UUID) (domain.Standort, error) {
	var s domain.Standort
	if err := r.db.QueryRow(ctx, `SELECT wetter_lat, wetter_lon FROM eegs WHERE id = $1`, eegID).Scan(&s.Lat, &s.Lon); err != nil {
		return domain.Standort{}, fmt.Errorf("get wetter standort: %w", err)
	}
	return s, nil
}

// SetNowcastStandort speichert den (bereits normalisierten) Wetterstandort.
func (r *EEGRepository) SetNowcastStandort(ctx context.Context, eegID uuid.UUID, s domain.Standort) error {
	if _, err := r.db.Exec(ctx, `UPDATE eegs SET wetter_lat = $2, wetter_lon = $3 WHERE id = $1`, eegID, s.Lat, s.Lon); err != nil {
		return fmt.Errorf("set wetter standort: %w", err)
	}
	return nil
}

// MeterPointAnlage liefert die Anlagendaten eines Zählpunkts dieser EEG.
func (r *EEGRepository) MeterPointAnlage(ctx context.Context, eegID, meterPointID uuid.UUID) (domain.Anlage, error) {
	var a domain.Anlage
	err := r.db.QueryRow(ctx,
		`SELECT pv_kwp::float8, speicher_kwh::float8 FROM meter_points WHERE id = $1 AND eeg_id = $2`,
		meterPointID, eegID).Scan(&a.PvKwp, &a.SpeicherKwh)
	if err != nil {
		return domain.Anlage{}, fmt.Errorf("get anlage: %w", ErrMeterPointNotInEEG)
	}
	return a, nil
}

// SetMeterPointAnlage speichert die (bereits geprüften) Anlagendaten.
func (r *EEGRepository) SetMeterPointAnlage(ctx context.Context, eegID, meterPointID uuid.UUID, a domain.Anlage) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE meter_points SET pv_kwp = $3, speicher_kwh = $4 WHERE id = $1 AND eeg_id = $2`,
		meterPointID, eegID, a.PvKwp, a.SpeicherKwh)
	if err != nil {
		return fmt.Errorf("set anlage: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrMeterPointNotInEEG
	}
	return nil
}

// NowcastAnlagenPerioden liefert die Anmeldeperioden der Erzeugungszählpunkte, die
// [from, to] berühren, mit ihren Anlagendaten — Eingabe für domain.KapazitaetJeTag.
// Perioden ohne meter_point_id (Zeile gelöscht) haben keine Anlagendaten und fehlen.
// Zählpunkte ganz ohne Periode (von Hand angelegt, nie per EDA bestätigt) zählen mit
// registriert_seit/abgemeldet_am ihrer Zeile.
func (r *EEGRepository) NowcastAnlagenPerioden(ctx context.Context, eegID uuid.UUID, from, to time.Time) ([]domain.AnlagenPeriode, error) {
	rows, err := r.db.Query(ctx, `
		SELECT zaehlpunkt, von, bis, generation_type, pv_kwp, speicher_kwh
		FROM (
			SELECT p.zaehlpunkt, p.registriert_seit AS von, p.abgemeldet_am AS bis, mp.generation_type,
			       mp.pv_kwp::float8 AS pv_kwp, mp.speicher_kwh::float8 AS speicher_kwh
			FROM meter_point_registration_periods p
			JOIN meter_points mp ON mp.id = p.meter_point_id
			WHERE p.eeg_id = $1 AND mp.energierichtung = 'GENERATION'
			UNION ALL
			SELECT mp.zaehlpunkt, mp.registriert_seit, mp.abgemeldet_am, mp.generation_type,
			       mp.pv_kwp::float8, mp.speicher_kwh::float8
			FROM meter_points mp
			WHERE mp.eeg_id = $1 AND mp.energierichtung = 'GENERATION'
			  AND mp.registriert_seit IS NOT NULL
			  AND NOT EXISTS (SELECT 1 FROM meter_point_registration_periods p WHERE p.meter_point_id = mp.id)
		) a
		WHERE von <= $3::date AND (bis IS NULL OR bis >= $2::date)
		ORDER BY zaehlpunkt, von`, eegID, from, to)
	if err != nil {
		return nil, fmt.Errorf("query anlagen perioden: %w", err)
	}
	defer rows.Close()

	var out []domain.AnlagenPeriode
	for rows.Next() {
		var p domain.AnlagenPeriode
		if err := rows.Scan(&p.Zaehlpunkt, &p.Von, &p.Bis, &p.GenerationType, &p.PvKwp, &p.SpeicherKwh); err != nil {
			return nil, fmt.Errorf("scan anlagen periode: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
