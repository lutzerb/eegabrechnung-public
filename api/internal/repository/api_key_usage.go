package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// CountUsage zählt einen Aufruf (nach der Antwort) in den Tageszähler des Schlüssels.
func (r *ServiceAuditRepository) CountUsage(ctx context.Context, apiKeyID uuid.UUID, eegID *uuid.UUID, write bool, status int) {
	eeg := uuid.Nil
	if eegID != nil {
		eeg = *eegID
	}
	w, e := 0, 0
	if write {
		w = 1
	}
	if status >= 400 {
		e = 1
	}
	_, _ = r.db.Exec(ctx,
		`INSERT INTO api_key_usage_daily (api_key_id, day, eeg_id, requests, writes, errors)
		 VALUES ($1, (now() AT TIME ZONE 'Europe/Vienna')::date, $2, 1, $3, $4)
		 ON CONFLICT (api_key_id, day, eeg_id) DO UPDATE
		 SET requests = api_key_usage_daily.requests + 1,
		     writes = api_key_usage_daily.writes + EXCLUDED.writes,
		     errors = api_key_usage_daily.errors + EXCLUDED.errors`,
		apiKeyID, eeg, w, e)
}

// KeyUsageRow ist eine Auswertungszeile je Monat und EEG.
type KeyUsageRow struct {
	Month       string // YYYY-MM (Wiener Zeit)
	EegID       uuid.UUID
	EegName     string
	Requests    int64
	Writes      int64
	Errors      int64
	Runs        int64 // Abrechnungsaufträge, die einen Lauf erzeugt haben
	Invoices    int64 // erzeugte Rechnungen/Gutschriften (ohne gelöschte Entwürfe)
	CreditNotes int64
	Finalized   int64 // Rechnungen in nicht mehr änderbarem Zustand (nicht draft/cancelled)
	Cancelled   int64
	TotalAmount float64
}

// UsageByKey liefert die Nutzung eines Schlüssels je Monat und EEG im Zeitraum [from, to).
// Zugriffe stammen aus api_key_usage_daily, Rechnungen aus den Abrechnungsaufträgen des Schlüssels
// (Monat = Anlage des Auftrags, Wiener Zeit). Fremde Organisationen liefern keine Zeilen.
func (r *ServiceAuditRepository) UsageByKey(ctx context.Context, orgID, apiKeyID uuid.UUID, from, to time.Time) ([]KeyUsageRow, error) {
	q := `
WITH k AS (SELECT id FROM api_keys WHERE id = $2 AND organization_id = $1),
acc AS (
  SELECT to_char(u.day, 'YYYY-MM') AS month, u.eeg_id,
         sum(u.requests) AS requests, sum(u.writes) AS writes, sum(u.errors) AS errors
  FROM api_key_usage_daily u JOIN k ON k.id = u.api_key_id
  WHERE u.day >= $3::date AND u.day < $4::date
  GROUP BY 1, 2
), inv AS (
  SELECT to_char((j.created_at AT TIME ZONE 'Europe/Vienna')::date, 'YYYY-MM') AS month, j.eeg_id,
         count(DISTINCT j.id) AS runs, count(i.id) AS invoices,
         count(i.id) FILTER (WHERE i.document_type = 'credit_note') AS credit_notes,
         count(i.id) FILTER (WHERE i.status NOT IN ('draft', 'cancelled')) AS finalized,
         count(i.id) FILTER (WHERE i.status = 'cancelled') AS cancelled,
         COALESCE(sum(i.total_amount) FILTER (WHERE i.status <> 'cancelled'), 0) AS total_amount
  FROM service_billing_jobs j JOIN k ON k.id = j.api_key_id
  LEFT JOIN invoices i ON i.billing_run_id = j.billing_run_id
  WHERE (j.created_at AT TIME ZONE 'Europe/Vienna')::date >= $3::date
    AND (j.created_at AT TIME ZONE 'Europe/Vienna')::date < $4::date
  GROUP BY 1, 2
)
SELECT COALESCE(a.month, v.month), COALESCE(a.eeg_id, v.eeg_id), COALESCE(e.name, ''),
       COALESCE(a.requests, 0), COALESCE(a.writes, 0), COALESCE(a.errors, 0),
       COALESCE(v.runs, 0), COALESCE(v.invoices, 0), COALESCE(v.credit_notes, 0),
       COALESCE(v.finalized, 0), COALESCE(v.cancelled, 0), COALESCE(v.total_amount, 0)::float8
FROM acc a FULL JOIN inv v ON v.month = a.month AND v.eeg_id = a.eeg_id
LEFT JOIN eegs e ON e.id = COALESCE(a.eeg_id, v.eeg_id)
ORDER BY 1, 3`
	rows, err := r.db.Query(ctx, q, orgID, apiKeyID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KeyUsageRow
	for rows.Next() {
		var u KeyUsageRow
		if err := rows.Scan(&u.Month, &u.EegID, &u.EegName, &u.Requests, &u.Writes, &u.Errors,
			&u.Runs, &u.Invoices, &u.CreditNotes, &u.Finalized, &u.Cancelled, &u.TotalAmount); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
