package repository

// Now-Cast-Freigabe: angenommene Texte je EEG (nowcast_freigaben) und die
// Energie je Mitglied für die Prüfung der Mindestgröße.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// ErrFreigabeLaeuftBereits: für diese Art läuft gleichzeitig eine andere Annahme.
var ErrFreigabeLaeuftBereits = errors.New("nowcast freigabe: concurrent acceptance")

const nowcastFreigabeSpalten = `id, art, fassung, pruefsumme, eeg_bezeichnung, angenommen_von, angenommen_name,
	angenommen_funktion, angenommen_am, ende_am, ende_grund, ende_von, ende_name`

// NowcastFreigaben liefert alle Annahmen der EEG, neueste zuerst.
func (r *EEGRepository) NowcastFreigaben(ctx context.Context, eegID uuid.UUID) ([]domain.NowcastFreigabe, error) {
	rows, err := r.db.Query(ctx, `SELECT `+nowcastFreigabeSpalten+`
		FROM nowcast_freigaben WHERE eeg_id = $1 ORDER BY angenommen_am DESC, id`, eegID)
	if err != nil {
		return nil, fmt.Errorf("query nowcast freigaben: %w", err)
	}
	defer rows.Close()
	out := []domain.NowcastFreigabe{}
	for rows.Next() {
		var f domain.NowcastFreigabe
		if err := rows.Scan(&f.ID, &f.Art, &f.Fassung, &f.Pruefsumme, &f.EEGBezeichnung, &f.AngenommenVon,
			&f.AngenommenName, &f.AngenommenFunktion, &f.AngenommenAm, &f.EndeAm, &f.EndeGrund, &f.EndeVon, &f.EndeName); err != nil {
			return nil, fmt.Errorf("scan nowcast freigabe: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// NowcastFreigabeAnnehmen speichert eine Annahme. Eine laufende Annahme derselben
// Art (ältere Fassung) wird dabei mit Grund "neue_fassung" beendet.
func (r *EEGRepository) NowcastFreigabeAnnehmen(ctx context.Context, eegID uuid.UUID, f domain.NowcastFreigabe) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `UPDATE nowcast_freigaben
		SET ende_am = now(), ende_grund = 'neue_fassung', ende_von = $3, ende_name = $4
		WHERE eeg_id = $1 AND art = $2 AND ende_am IS NULL`,
		eegID, f.Art, f.AngenommenVon, f.AngenommenName); err != nil {
		return fmt.Errorf("end previous freigabe: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO nowcast_freigaben
		(eeg_id, art, fassung, pruefsumme, eeg_bezeichnung, angenommen_von, angenommen_name, angenommen_funktion)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		eegID, f.Art, f.Fassung, f.Pruefsumme, f.EEGBezeichnung, f.AngenommenVon, f.AngenommenName, f.AngenommenFunktion); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrFreigabeLaeuftBereits
		}
		return fmt.Errorf("insert freigabe: %w", err)
	}
	return tx.Commit(ctx)
}

// NowcastFreigabeWiderrufen beendet alle laufenden Annahmen der EEG (Freigabe und
// AV-Vertrag) mit Grund "widerruf" und liefert ihre Anzahl.
func (r *EEGRepository) NowcastFreigabeWiderrufen(ctx context.Context, eegID uuid.UUID, von *uuid.UUID, name string) (int64, error) {
	tag, err := r.db.Exec(ctx, `UPDATE nowcast_freigaben
		SET ende_am = now(), ende_grund = 'widerruf', ende_von = $2, ende_name = $3
		WHERE eeg_id = $1 AND ende_am IS NULL`, eegID, von, name)
	if err != nil {
		return 0, fmt.Errorf("widerruf: %w", err)
	}
	return tag.RowsAffected(), nil
}

// UserName liefert den Namen eines Benutzerkontos ("" wenn unbekannt).
func (r *EEGRepository) UserName(ctx context.Context, userID uuid.UUID) string {
	var name string
	if err := r.db.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, userID).Scan(&name); err != nil {
		return ""
	}
	return name
}

// NowcastEnergieJeMitglied summiert wh_total (kWh, siehe CLAUDE.md) je Mitglied
// und Richtung über [von, bis) aus den Messwerten der Zählpunkte dieser EEG. L3
// (ungültig) zählt wie in der Abrechnung nicht.
func (r *EEGRepository) NowcastEnergieJeMitglied(ctx context.Context, eegID uuid.UUID, von, bis time.Time) (bezug, einspeisung []float64, err error) {
	rows, err := r.db.Query(ctx, `
		SELECT mp.energierichtung, SUM(er.wh_total)::float8
		FROM energy_readings er
		JOIN meter_points mp ON mp.id = er.meter_point_id
		WHERE mp.eeg_id = $1 AND er.ts >= $2 AND er.ts < $3 AND er.quality <> 'L3'
		GROUP BY mp.energierichtung, mp.member_id`, eegID, von, bis)
	if err != nil {
		return nil, nil, fmt.Errorf("query energie je mitglied: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var richtung string
		var kwh float64
		if err := rows.Scan(&richtung, &kwh); err != nil {
			return nil, nil, fmt.Errorf("scan energie je mitglied: %w", err)
		}
		switch richtung {
		case "CONSUMPTION":
			bezug = append(bezug, kwh)
		case "GENERATION":
			einspeisung = append(einspeisung, kwh)
		}
	}
	return bezug, einspeisung, rows.Err()
}
