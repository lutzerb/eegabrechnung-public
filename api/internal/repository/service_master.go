package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// Erweiterungen der Repositories für die Service-API (Stammdaten-Abgleich über external_id).
// Eigene Datei, damit die bestehenden Scans/Queries der UI-Pfade unverändert bleiben.

// ErrNotFound: Datensatz existiert nicht (im angefragten Scope).
var ErrNotFound = errors.New("not found")

// IsUniqueViolation meldet, ob err ein Unique-Verstoß (SQLSTATE 23505) ist; constraint (ggf. leer)
// liefert den Namen des verletzten Index.
func IsUniqueViolation(err error) (constraint string, ok bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName, true
	}
	return "", false
}

// GetByExternalID liefert das Mitglied der EEG mit dieser externen ID.
func (r *MemberRepository) GetByExternalID(ctx context.Context, eegID uuid.UUID, externalID string) (*domain.Member, error) {
	var m domain.Member
	err := scanMember(r.db.QueryRow(ctx,
		`SELECT `+memberCols+` FROM members WHERE eeg_id = $1 AND external_id = $2`, eegID, externalID), &m)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return &m, nil
}

// ExternalIDs liefert members.id → external_id für alle Mitglieder der EEG mit externer ID.
func (r *MemberRepository) ExternalIDs(ctx context.Context, eegID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := r.db.Query(ctx, `SELECT id, external_id FROM members WHERE eeg_id = $1 AND external_id IS NOT NULL`, eegID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var ext string
		if err := rows.Scan(&id, &ext); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out[id] = ext
	}
	return out, rows.Err()
}

// CreateWithExternalID legt ein Mitglied an und setzt dabei atomar die externe ID.
func (r *MemberRepository) CreateWithExternalID(ctx context.Context, m *domain.Member, externalID string) error {
	if m.Status == "" {
		m.Status = "ACTIVE"
	}
	q := `INSERT INTO members (eeg_id, mitglieds_nr, kundenkonto, name1, name2, email, iban, strasse, plz, ort, business_role, uid_nummer, use_vat, vat_pct, status, beitritt_datum, austritt_datum, tariff_schedule_id, external_id, sepa_mandate_signed_at, sepa_mandate_signed_ip, sepa_mandate_text,
	                           titel, telefon, kontoinhaber, bankname)
	      VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26)
	      RETURNING id, created_at`
	return r.db.QueryRow(ctx, q,
		m.EegID, m.MitgliedsNr, m.Kundenkonto, m.Name1, m.Name2, m.Email, m.IBAN, m.Strasse, m.Plz, m.Ort,
		m.BusinessRole, m.UidNummer, m.UseVat, m.VatPct, m.Status,
		m.BeitrittsDatum, m.AustrittsDatum, m.TariffScheduleID, externalID,
		m.SepaMandateSignedAt, m.SepaMandateSignedIP, m.SepaMandateText,
		m.Titel, m.Telefon, m.Kontoinhaber, m.Bankname,
	).Scan(&m.ID, &m.CreatedAt)
}

// SetMandateFields setzt die Mandats-Nachweisfelder (IBAN bleibt unberührt).
func (r *MemberRepository) SetMandateFields(ctx context.Context, memberID uuid.UUID, signedAt *time.Time, ip, text string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE members SET sepa_mandate_signed_at = $2, sepa_mandate_signed_ip = $3, sepa_mandate_text = $4, sepa_mandate_quelle = '' WHERE id = $1`,
		memberID, signedAt, ip, text)
	if err != nil {
		return fmt.Errorf("set mandate fields: %w", err)
	}
	return nil
}

// CountOpenInvoices zählt noch nicht abgeschlossene Rechnungen (draft/pending) des Mitglieds.
func (r *MemberRepository) CountOpenInvoices(ctx context.Context, memberID uuid.UUID) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE member_id = $1 AND status IN ('draft','pending')`, memberID).Scan(&n)
	return n, err
}

// TariffIDByExternalID liefert die ID des Tarifplans mit dieser externen ID (EEG-weit, nicht Individualtarif).
func (r *MemberRepository) TariffIDByExternalID(ctx context.Context, eegID uuid.UUID, externalID string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRow(ctx,
		`SELECT id FROM tariff_schedules WHERE eeg_id = $1 AND external_id = $2 AND member_id IS NULL`, eegID, externalID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// TariffExternalIDs liefert tariff_schedules.id → external_id (nur mit externer ID).
func (r *MemberRepository) TariffExternalIDs(ctx context.Context, eegID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := r.db.Query(ctx, `SELECT id, external_id FROM tariff_schedules WHERE eeg_id = $1 AND external_id IS NOT NULL`, eegID)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var ext string
		if err := rows.Scan(&id, &ext); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out[id] = ext
	}
	return out, rows.Err()
}

// GetLatestAnyByZaehlpunkt liefert die jüngste Zeile (auch abgemeldet) eines Zählpunkts der EEG.
// Aktive Zeilen haben Vorrang vor abgemeldeten.
func (r *MeterPointRepository) GetLatestAnyByZaehlpunkt(ctx context.Context, eegID uuid.UUID, zaehlpunkt string) (*domain.MeterPoint, error) {
	var mp domain.MeterPoint
	err := scanMeterPoint(r.db.QueryRow(ctx,
		`SELECT `+selectMeterPoint+` FROM meter_points WHERE eeg_id = $1 AND zaehlpunkt = $2
		 ORDER BY (abgemeldet_am IS NULL) DESC, created_at DESC LIMIT 1`, eegID, zaehlpunkt), &mp)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return &mp, nil
}

// SetExternalID setzt die externe ID eines Mitglieds, das noch keine hat (Übernahme eines bereits
// vorhandenen Mitglieds in die Service-Verwaltung). Liefert false, wenn bereits eine gesetzt war.
func (r *MemberRepository) SetExternalID(ctx context.Context, memberID uuid.UUID, externalID string) (bool, error) {
	tag, err := r.db.Exec(ctx, `UPDATE members SET external_id = $2 WHERE id = $1 AND external_id IS NULL`, memberID, externalID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ---- Tarifpläne (Service-API) ----

// ErrDefaultPlanChange: der Standardtarif kann nicht abgewählt, deaktiviert oder gelöscht werden.
var ErrDefaultPlanChange = errors.New("der Standardtarif kann nicht abgewählt, deaktiviert oder gelöscht werden — stattdessen einen anderen Plan zum Standardtarif machen")

// ErrPlanHasMembers: dem Plan sind Mitglieder zugewiesen.
var ErrPlanHasMembers = errors.New("dem Plan sind Mitglieder zugewiesen")

// PlanOverrides sind die Gebühren-Overrides eines Plans (nil = erbt, 0 = befreit).
type PlanOverrides struct {
	FreeKwh, DiscountPct, MeterFeeEur, ParticipationFeeEur, ZaehlpunktsGebuehrEur *float64
	ServicegebuehrBezugCtKwh, ServicegebuehrEinspeisungCtKwh                      *float64
}

// PlanWrite beschreibt den gewünschten Zustand eines Tarifplans (Vollersatz).
type PlanWrite struct {
	Name        string
	Granularity string
	Overrides   PlanOverrides
	Entries     []domain.TariffEntry
	Standard    bool // nur EEG-weite Pläne
	Active      bool
}

// UpsertPlan legt einen Tarifplan über seine externe ID an oder ersetzt ihn vollständig (Preisverlauf
// inklusive) — alles in einer Transaktion. memberID == nil: EEG-weiter Plan; sonst Individualtarif des Mitglieds.
func (r *TariffRepository) UpsertPlan(ctx context.Context, eegID uuid.UUID, memberID *uuid.UUID, ext string, w PlanWrite) (uuid.UUID, bool, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var id uuid.UUID
	var wasDefault, created bool
	err = tx.QueryRow(ctx,
		`SELECT id, is_default FROM tariff_schedules
		 WHERE eeg_id = $1 AND external_id = $2 AND member_id IS NOT DISTINCT FROM $3 FOR UPDATE`,
		eegID, ext, memberID).Scan(&id, &wasDefault)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		created = true
		err = tx.QueryRow(ctx,
			`INSERT INTO tariff_schedules
			   (eeg_id, member_id, name, granularity, is_active, external_id,
			    free_kwh_override, discount_pct_override, meter_fee_eur_override,
			    participation_fee_eur_override, zaehlpunkts_gebuehr_eur_override,
			    servicegebuehr_bezug_ct_kwh_override, servicegebuehr_einspeisung_ct_kwh_override)
			 VALUES ($1, $2, $3, $4, false, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
			eegID, memberID, w.Name, w.Granularity, ext,
			w.Overrides.FreeKwh, w.Overrides.DiscountPct, w.Overrides.MeterFeeEur,
			w.Overrides.ParticipationFeeEur, w.Overrides.ZaehlpunktsGebuehrEur,
			w.Overrides.ServicegebuehrBezugCtKwh, w.Overrides.ServicegebuehrEinspeisungCtKwh).Scan(&id)
		if err != nil {
			return uuid.Nil, false, err
		}
	case err != nil:
		return uuid.Nil, false, err
	default:
		if wasDefault && !w.Standard {
			return uuid.Nil, false, ErrDefaultPlanChange
		}
		if _, err := tx.Exec(ctx,
			`UPDATE tariff_schedules SET name = $2, granularity = $3,
			   free_kwh_override = $4, discount_pct_override = $5, meter_fee_eur_override = $6,
			   participation_fee_eur_override = $7, zaehlpunkts_gebuehr_eur_override = $8,
			   servicegebuehr_bezug_ct_kwh_override = $9, servicegebuehr_einspeisung_ct_kwh_override = $10
			 WHERE id = $1`,
			id, w.Name, w.Granularity,
			w.Overrides.FreeKwh, w.Overrides.DiscountPct, w.Overrides.MeterFeeEur,
			w.Overrides.ParticipationFeeEur, w.Overrides.ZaehlpunktsGebuehrEur,
			w.Overrides.ServicegebuehrBezugCtKwh, w.Overrides.ServicegebuehrEinspeisungCtKwh); err != nil {
			return uuid.Nil, false, err
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM tariff_entries WHERE schedule_id = $1`, id); err != nil {
		return uuid.Nil, false, err
	}
	for _, e := range w.Entries {
		if _, err := tx.Exec(ctx,
			`INSERT INTO tariff_entries (schedule_id, valid_from, valid_until, energy_price, producer_price) VALUES ($1, $2, $3, $4, $5)`,
			id, e.ValidFrom, e.ValidUntil, e.EnergyPrice, e.ProducerPrice); err != nil {
			return uuid.Nil, false, fmt.Errorf("preis ab %v: %w", e.ValidFrom, err)
		}
	}

	if memberID == nil {
		if w.Standard {
			if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_default = false WHERE eeg_id = $1 AND member_id IS NULL AND is_default AND id <> $2`, eegID, id); err != nil {
				return uuid.Nil, false, err
			}
			if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_default = true, is_active = true WHERE id = $1`, id); err != nil {
				return uuid.Nil, false, err
			}
		} else if w.Active {
			if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_active = true WHERE id = $1`, id); err != nil {
				return uuid.Nil, false, err
			}
			// Hat die EEG noch keinen Standardtarif, wird der erste aktivierte Plan einer.
			if _, err := tx.Exec(ctx,
				`UPDATE tariff_schedules SET is_default = true
				 WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM tariff_schedules WHERE eeg_id = $2 AND member_id IS NULL AND is_default)`,
				id, eegID); err != nil {
				return uuid.Nil, false, err
			}
		} else {
			var n int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM members WHERE tariff_schedule_id = $1`, id).Scan(&n); err != nil {
				return uuid.Nil, false, err
			}
			if n > 0 {
				return uuid.Nil, false, ErrPlanHasMembers
			}
			if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_active = false WHERE id = $1`, id); err != nil {
				return uuid.Nil, false, err
			}
		}
	} else if w.Active {
		if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_active = false WHERE eeg_id = $1 AND member_id = $2 AND id <> $3`, eegID, *memberID, id); err != nil {
			return uuid.Nil, false, err
		}
		if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_active = true WHERE id = $1`, id); err != nil {
			return uuid.Nil, false, err
		}
	} else if _, err := tx.Exec(ctx, `UPDATE tariff_schedules SET is_active = false WHERE id = $1`, id); err != nil {
		return uuid.Nil, false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, false, err
	}
	return id, created, nil
}

// PlanIDByExternalID liefert die ID eines Plans (memberID == nil: EEG-weit, sonst Individualtarif des Mitglieds).
func (r *TariffRepository) PlanIDByExternalID(ctx context.Context, eegID uuid.UUID, memberID *uuid.UUID, ext string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRow(ctx,
		`SELECT id FROM tariff_schedules WHERE eeg_id = $1 AND external_id = $2 AND member_id IS NOT DISTINCT FROM $3`,
		eegID, ext, memberID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// DeletePlan löscht einen Plan; Standardtarif und Pläne mit zugewiesenen Mitgliedern sind geschützt.
func (r *TariffRepository) DeletePlan(ctx context.Context, eegID, id uuid.UUID) error {
	var isDefault bool
	var assigned int
	err := r.db.QueryRow(ctx,
		`SELECT is_default, (SELECT COUNT(*) FROM members WHERE tariff_schedule_id = ts.id) FROM tariff_schedules ts WHERE id = $1 AND eeg_id = $2`,
		id, eegID).Scan(&isDefault, &assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if isDefault {
		return ErrDefaultPlanChange
	}
	if assigned > 0 {
		return ErrPlanHasMembers
	}
	_, err = r.db.Exec(ctx, `DELETE FROM tariff_schedules WHERE id = $1 AND eeg_id = $2`, id, eegID)
	return err
}

// CountInvoices zählt alle Rechnungen/Gutschriften der EEG (Nummernkreis-Änderungen sind danach eingeschränkt).
func (r *EEGRepository) CountInvoices(ctx context.Context, eegID uuid.UUID) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE eeg_id = $1`, eegID).Scan(&n)
	return n, err
}

// ---- Messwerte (Service-API) ----

// BatchResult beschreibt, was ein Batch-Upsert bewirkt hat.
type BatchResult struct {
	Inserted, Updated, Unchanged, Skipped int
}

// UpsertReadingsBatch schreibt Messwerte in EINER Transaktion (alles oder nichts) mengenbasiert statt
// zeilenweise. Die Einträge müssen je (meter_point_id, ts) eindeutig sein. skipExisting: vorhandene Werte
// bleiben unberührt. dryRun: nur zählen, nichts schreiben.
func (r *ReadingRepository) UpsertReadingsBatch(ctx context.Context, readings []domain.EnergyReading, skipExisting, dryRun bool) (BatchResult, error) {
	var res BatchResult
	if len(readings) == 0 {
		return res, nil
	}
	n := len(readings)
	mp := make([]uuid.UUID, n)
	ts := make([]time.Time, n)
	tot := make([]float64, n)
	com := make([]float64, n)
	self := make([]float64, n)
	src := make([]string, n)
	q := make([]string, n)
	for i, rd := range readings {
		mp[i], ts[i], tot[i], com[i], self[i], src[i], q[i] = rd.MeterPointID, rd.Ts, rd.WhTotal, rd.WhCommunity, rd.WhSelf, rd.Source, rd.Quality
	}
	const input = `unnest($1::uuid[], $2::timestamptz[], $3::numeric[], $4::numeric[], $5::numeric[], $6::text[], $7::text[])
	               AS i(mp, ts, tot, com, self, src, q)`

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var existing, same int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE er.wh_total = i.tot AND er.wh_community = i.com AND er.wh_self = i.self AND er.quality = i.q)
		FROM `+input+` JOIN energy_readings er ON er.meter_point_id = i.mp AND er.ts = i.ts`,
		mp, ts, tot, com, self, src, q).Scan(&existing, &same); err != nil {
		return res, fmt.Errorf("count existing: %w", err)
	}
	res.Inserted = n - existing
	if skipExisting {
		res.Skipped = existing
	} else {
		res.Unchanged = same
		res.Updated = existing - same
	}
	if dryRun {
		return res, nil
	}
	conflict := `DO NOTHING`
	if !skipExisting {
		conflict = `DO UPDATE SET wh_total = EXCLUDED.wh_total, wh_community = EXCLUDED.wh_community, wh_self = EXCLUDED.wh_self,
		            source = EXCLUDED.source, quality = EXCLUDED.quality
		            WHERE (energy_readings.wh_total, energy_readings.wh_community, energy_readings.wh_self, energy_readings.quality)
		                  IS DISTINCT FROM (EXCLUDED.wh_total, EXCLUDED.wh_community, EXCLUDED.wh_self, EXCLUDED.quality)`
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO energy_readings (meter_point_id, ts, wh_total, wh_community, wh_self, source, quality)
		SELECT mp, ts, tot, com, self, src, q FROM `+input+`
		ON CONFLICT (meter_point_id, ts) `+conflict,
		mp, ts, tot, com, self, src, q); err != nil {
		return res, fmt.Errorf("upsert: %w", err)
	}
	return res, tx.Commit(ctx)
}

// ServiceReading ist ein gespeicherter Messwert samt Richtung des Zählpunkts.
type ServiceReading struct {
	Ts              time.Time
	Total           float64
	Community       float64
	Self            float64
	Quality         string
	Energierichtung string
}

// ListReadingsForZaehlpunkt liefert Messwerte eines Zählpunkts der EEG im Zeitraum [from, to), aufsteigend
// nach Zeit, ab (exklusive) after. limit+1 Zeilen, damit der Aufrufer „weitere Seite“ erkennt.
func (r *ReadingRepository) ListReadingsForZaehlpunkt(ctx context.Context, eegID uuid.UUID, zaehlpunkt string, from, to time.Time, after *time.Time, limit int) ([]ServiceReading, error) {
	lower := from
	args := []any{eegID, zaehlpunkt, to, limit + 1}
	cond := `er.ts >= $5`
	if after != nil {
		cond = `er.ts > $5`
		lower = *after
	}
	args = append(args, lower)
	rows, err := r.db.Query(ctx, `
		SELECT er.ts, er.wh_total, er.wh_community, er.wh_self, er.quality, mp.energierichtung
		FROM energy_readings er JOIN meter_points mp ON mp.id = er.meter_point_id
		WHERE mp.eeg_id = $1 AND mp.zaehlpunkt = $2 AND er.ts < $3 AND `+cond+`
		ORDER BY er.ts LIMIT $4`, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	var out []ServiceReading
	for rows.Next() {
		var s ServiceReading
		if err := rows.Scan(&s.Ts, &s.Total, &s.Community, &s.Self, &s.Quality, &s.Energierichtung); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ClearPaid macht eine Zahlungsmeldung rückgängig (Status zurück auf sent bzw. draft, paid_at leer).
func (r *InvoiceRepository) ClearPaid(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.Exec(ctx,
		`UPDATE invoices SET status = CASE WHEN sent_at IS NOT NULL THEN 'sent' ELSE 'draft' END, paid_at = NULL
		 WHERE id = $1 AND status = 'paid'`, id)
	return err
}

// UpdateResult ersetzt das Ergebnis-JSON eines Abrechnungsauftrags (z. B. Versandergebnis).
func (r *ServiceBillingJobRepository) UpdateResult(ctx context.Context, id uuid.UUID, result []byte) error {
	_, err := r.db.Exec(ctx, `UPDATE service_billing_jobs SET result = $2 WHERE id = $1`, id, result)
	return err
}
