package repository

// Abfragen für die „Lastspitze" im Mitgliederportal — die höchste
// Viertelstunden-Leistung je Kalendermonat, auf der ab 2027 der Leistungspreis im
// Netzentgelt aufsetzt — und der EEG-Schalter eegs.load_peak_portal_enabled.
//
// Einheiten: energy_readings.wh_total ist trotz des Namens kWh je Viertelstunde
// (siehe CLAUDE.md, „Energy Unit Convention"). Die mittlere Leistung der Viertelstunde
// ist daher wh_total × 4 in kW. ts markiert den Beginn des Intervalls.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LoadPeakMeterPoint ist ein Verbrauchs-Zählpunkt des Mitglieds.
type LoadPeakMeterPoint struct {
	ID           uuid.UUID
	Zaehlpunkt   string
	AbgemeldetAm *time.Time
}

// LoadPeakMonthRow fasst einen Zählpunkt-Monat zusammen (Wiener Kalendermonat).
type LoadPeakMonthRow struct {
	MeterPointID uuid.UUID
	Month        string // YYYY-MM
	Slots        int
	PeakKw       float64
	PeakAt       time.Time // Beginn der höchsten Viertelstunde
	QhOver       int       // Viertelstunden über der Schwelle
	DaysOver     int       // Tage mit mindestens einer solchen Viertelstunde
}

// LoadPeakReading ist ein einzelner Viertelstundenwert als Leistung.
type LoadPeakReading struct {
	Ts time.Time
	Kw float64
}

// LoadPeakMeterPoints liefert die Verbrauchs-Zählpunkte des Mitglieds, die im
// Zeitraum ab from noch angemeldet waren. Erzeugungs-Zählpunkte haben keinen
// Leistungspreis und fehlen bewusst.
func (r *ReadingRepository) LoadPeakMeterPoints(ctx context.Context, eegID, memberID uuid.UUID, from time.Time) ([]LoadPeakMeterPoint, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, zaehlpunkt, abgemeldet_am
		  FROM meter_points
		 WHERE eeg_id = $1 AND member_id = $2
		   AND energierichtung = 'CONSUMPTION'
		   AND (abgemeldet_am IS NULL OR abgemeldet_am >= $3::date)
		 ORDER BY zaehlpunkt`,
		eegID, memberID, from,
	)
	if err != nil {
		return nil, fmt.Errorf("load peak meter points: %w", err)
	}
	defer rows.Close()
	var out []LoadPeakMeterPoint
	for rows.Next() {
		var mp LoadPeakMeterPoint
		if err := rows.Scan(&mp.ID, &mp.Zaehlpunkt, &mp.AbgemeldetAm); err != nil {
			return nil, fmt.Errorf("scan load peak meter point: %w", err)
		}
		out = append(out, mp)
	}
	return out, rows.Err()
}

// LoadPeakMonths liefert je Verbrauchs-Zählpunkt des Mitglieds und Wiener
// Kalendermonat im Zeitraum [from, to) die höchste Viertelstunde und wie oft die
// Schwelle überschritten wurde. L3-Werte (vom Netzbetreiber als fehlerhaft markiert)
// zählen nicht.
func (r *ReadingRepository) LoadPeakMonths(ctx context.Context, eegID, memberID uuid.UUID, from, to time.Time, thresholdKw float64) ([]LoadPeakMonthRow, error) {
	rows, err := r.db.Query(ctx, `
		WITH q AS (
		  SELECT er.meter_point_id,
		         er.ts,
		         er.wh_total::float8 * 4 AS kw,
		         er.ts AT TIME ZONE 'Europe/Vienna' AS local_ts
		    FROM energy_readings er
		    JOIN meter_points mp ON mp.id = er.meter_point_id
		   WHERE mp.eeg_id = $1 AND mp.member_id = $2
		     AND mp.energierichtung = 'CONSUMPTION'
		     AND er.quality <> 'L3'
		     AND er.ts >= $3 AND er.ts < $4
		)
		SELECT meter_point_id,
		       to_char(date_trunc('month', local_ts), 'YYYY-MM') AS month,
		       count(*)::int,
		       max(kw),
		       (array_agg(ts ORDER BY kw DESC, ts))[1],
		       (count(*) FILTER (WHERE kw > $5))::int,
		       (count(DISTINCT local_ts::date) FILTER (WHERE kw > $5))::int
		  FROM q
		 GROUP BY meter_point_id, month
		 ORDER BY meter_point_id, month`,
		eegID, memberID, from, to, thresholdKw,
	)
	if err != nil {
		return nil, fmt.Errorf("load peak months: %w", err)
	}
	defer rows.Close()
	var out []LoadPeakMonthRow
	for rows.Next() {
		var m LoadPeakMonthRow
		if err := rows.Scan(&m.MeterPointID, &m.Month, &m.Slots, &m.PeakKw, &m.PeakAt, &m.QhOver, &m.DaysOver); err != nil {
			return nil, fmt.Errorf("scan load peak month: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LoadPeakReadings liefert die Viertelstundenwerte eines Verbrauchs-Zählpunkts im
// Zeitraum [from, to) als Leistung. ok ist false, wenn der Zählpunkt nicht dem
// Mitglied gehört oder kein Verbrauchs-Zählpunkt ist — der Aufrufer antwortet dann
// mit 404, ohne zu verraten, ob es ihn gibt.
func (r *ReadingRepository) LoadPeakReadings(ctx context.Context, eegID, memberID, meterPointID uuid.UUID, from, to time.Time) (zaehlpunkt string, readings []LoadPeakReading, ok bool, err error) {
	if err := r.db.QueryRow(ctx, `
		SELECT zaehlpunkt FROM meter_points
		 WHERE id = $1 AND eeg_id = $2 AND member_id = $3
		   AND energierichtung = 'CONSUMPTION'`,
		meterPointID, eegID, memberID,
	).Scan(&zaehlpunkt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil, false, nil
		}
		return "", nil, false, fmt.Errorf("load peak meter point: %w", err)
	}
	rows, err := r.db.Query(ctx, `
		SELECT ts, wh_total::float8 * 4
		  FROM energy_readings
		 WHERE meter_point_id = $1
		   AND quality <> 'L3'
		   AND ts >= $2 AND ts < $3
		 ORDER BY ts`,
		meterPointID, from, to,
	)
	if err != nil {
		return "", nil, false, fmt.Errorf("load peak readings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var x LoadPeakReading
		if err := rows.Scan(&x.Ts, &x.Kw); err != nil {
			return "", nil, false, fmt.Errorf("scan load peak reading: %w", err)
		}
		readings = append(readings, x)
	}
	if err := rows.Err(); err != nil {
		return "", nil, false, err
	}
	return zaehlpunkt, readings, true, nil
}

// LoadPeakPortalEnabled reports whether the member portal shows the "Lastspitze" tab
// for this EEG (eegs.load_peak_portal_enabled).
func (r *EEGRepository) LoadPeakPortalEnabled(ctx context.Context, eegID uuid.UUID) (bool, error) {
	var enabled bool
	err := r.db.QueryRow(ctx, `SELECT load_peak_portal_enabled FROM eegs WHERE id = $1`, eegID).Scan(&enabled)
	if err != nil {
		return false, fmt.Errorf("get load_peak_portal_enabled: %w", err)
	}
	return enabled, nil
}

// SetLoadPeakPortalEnabled switches the portal tab on or off.
func (r *EEGRepository) SetLoadPeakPortalEnabled(ctx context.Context, eegID uuid.UUID, enabled bool) error {
	if _, err := r.db.Exec(ctx, `UPDATE eegs SET load_peak_portal_enabled = $2 WHERE id = $1`, eegID, enabled); err != nil {
		return fmt.Errorf("set load_peak_portal_enabled: %w", err)
	}
	return nil
}

// LoadPeakInfoURL returns the optional explanation link of the "Lastspitze" tab
// (eegs.load_peak_info_url); "" = no link.
func (r *EEGRepository) LoadPeakInfoURL(ctx context.Context, eegID uuid.UUID) (string, error) {
	var u string
	if err := r.db.QueryRow(ctx, `SELECT load_peak_info_url FROM eegs WHERE id = $1`, eegID).Scan(&u); err != nil {
		return "", fmt.Errorf("get load_peak_info_url: %w", err)
	}
	return u, nil
}

// SetLoadPeakInfoURL stores the explanation link; "" removes it.
func (r *EEGRepository) SetLoadPeakInfoURL(ctx context.Context, eegID uuid.UUID, u string) error {
	if _, err := r.db.Exec(ctx, `UPDATE eegs SET load_peak_info_url = $2 WHERE id = $1`, eegID, u); err != nil {
		return fmt.Errorf("set load_peak_info_url: %w", err)
	}
	return nil
}
