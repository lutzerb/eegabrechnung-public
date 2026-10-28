package repository

// Abfragen für den „bisher offenen Betrag" im Mitgliederportal. Die Spalte
// eegs.min_invoice_amount_eur ist bewusst nicht Teil des großen EEG-Scans in eeg.go,
// sondern wird hier gelesen und geschrieben.

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// GetMinInvoiceAmountEur liefert den Mindestbetrag je Rechnung (Migration 123).
// 0 = keine Schwelle.
func (r *EEGRepository) GetMinInvoiceAmountEur(ctx context.Context, eegID uuid.UUID) (float64, error) {
	var v float64
	if err := r.db.QueryRow(ctx,
		`SELECT min_invoice_amount_eur::float8 FROM eegs WHERE id = $1`, eegID,
	).Scan(&v); err != nil {
		return 0, fmt.Errorf("get min_invoice_amount_eur: %w", err)
	}
	return v, nil
}

// SetMinInvoiceAmountEur setzt den Mindestbetrag je Rechnung.
func (r *EEGRepository) SetMinInvoiceAmountEur(ctx context.Context, eegID uuid.UUID, v float64) error {
	if _, err := r.db.Exec(ctx,
		`UPDATE eegs SET min_invoice_amount_eur = $2 WHERE id = $1`, eegID, v,
	); err != nil {
		return fmt.Errorf("set min_invoice_amount_eur: %w", err)
	}
	return nil
}

// LastBilledPeriodEnd liefert das späteste period_end aller gültigen Rechnungen und
// Gutschriften des Mitglieds — dieselbe Auswahl wie ListByMember (ohne Entwürfe und
// Stornos). nil, wenn das Mitglied noch nie abgerechnet wurde. period_end ist ein
// DATE; pgx liefert es als Mitternacht UTC, gemeint ist der Wiener Kalendertag.
func (r *InvoiceRepository) LastBilledPeriodEnd(ctx context.Context, eegID, memberID uuid.UUID) (*time.Time, error) {
	var t *time.Time
	if err := r.db.QueryRow(ctx, `
		SELECT MAX(period_end) FROM invoices
		 WHERE eeg_id = $1 AND member_id = $2
		   AND status NOT IN ('draft', 'cancelled')`,
		eegID, memberID,
	).Scan(&t); err != nil {
		return nil, fmt.Errorf("last billed period_end: %w", err)
	}
	return t, nil
}

// MemberDataWindow liefert für die Zählpunkte eines Mitglieds den ersten und den
// letzten abrechenbaren Messwert (Qualität L0–L2, L3 wird nie abgerechnet).
//
// last ist der Stand des am weitesten zurückliegenden noch aktiven Zählpunkts
// (abgemeldet_am IS NULL) — erst bis dorthin sind alle Zählpunkte des Mitglieds
// vollständig. Hat kein aktiver Zählpunkt Daten (z. B. nach dem Austritt), zählt der
// jüngste Wert über alle Zählpunkte. nil/nil, wenn es gar keine Daten gibt.
//
// Je Zählpunkt ein Index-Lookup über UNIQUE(meter_point_id, ts) statt eines
// Aggregats über alle Messwerte.
func (r *ReadingRepository) MemberDataWindow(ctx context.Context, eegID, memberID uuid.UUID) (first, last *time.Time, err error) {
	if err := r.db.QueryRow(ctx, `
		SELECT MIN(x.first_ts),
		       COALESCE(MIN(x.last_ts) FILTER (WHERE x.active), MAX(x.last_ts))
		  FROM (
		    SELECT mp.abgemeldet_am IS NULL AS active,
		           (SELECT er.ts FROM energy_readings er
		             WHERE er.meter_point_id = mp.id AND er.quality <> 'L3'
		             ORDER BY er.ts ASC LIMIT 1) AS first_ts,
		           (SELECT er.ts FROM energy_readings er
		             WHERE er.meter_point_id = mp.id AND er.quality <> 'L3'
		             ORDER BY er.ts DESC LIMIT 1) AS last_ts
		      FROM meter_points mp
		     WHERE mp.eeg_id = $1 AND mp.member_id = $2
		  ) x`,
		eegID, memberID,
	).Scan(&first, &last); err != nil {
		return nil, nil, fmt.Errorf("member data window: %w", err)
	}
	return first, last, nil
}
