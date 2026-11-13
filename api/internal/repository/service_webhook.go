package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ServiceWebhook ist ein Webhook-Endpunkt einer Organisation (Secrets verschlüsselt).
type ServiceWebhook struct {
	ID              uuid.UUID
	OrganizationID  uuid.UUID
	EegID           *uuid.UUID
	URL             string
	Events          []string
	Active          bool
	SecretEnc       string
	PrevSecretEnc   *string
	PrevSecretUntil *time.Time
	CreatedAt       time.Time
	LastStatus      string // Status der jüngsten Zustellung (leer, wenn noch keine)
}

// WebhookDelivery ist ein Zustellversuch-Datensatz (ein Ereignis an einen Endpunkt).
type WebhookDelivery struct {
	ID            uuid.UUID
	WebhookID     uuid.UUID
	EventID       uuid.UUID
	EegID         uuid.UUID
	Event         string
	Payload       json.RawMessage
	Attempt       int
	Status        string
	HTTPStatus    *int
	Error         string
	NextAttemptAt *time.Time
	CreatedAt     time.Time
	DeliveredAt   *time.Time
}

type ServiceWebhookRepository struct {
	db *pgxpool.Pool
}

func NewServiceWebhookRepository(db *pgxpool.Pool) *ServiceWebhookRepository {
	return &ServiceWebhookRepository{db: db}
}

const hookCols = `w.id, w.organization_id, w.eeg_id, w.url, w.events, w.active, w.secret_enc, w.prev_secret_enc, w.prev_secret_until, w.created_at,
	COALESCE((SELECT d.status FROM service_webhook_deliveries d WHERE d.webhook_id = w.id ORDER BY d.created_at DESC LIMIT 1), '')`

func scanHook(row pgx.Row, h *ServiceWebhook) error {
	return row.Scan(&h.ID, &h.OrganizationID, &h.EegID, &h.URL, &h.Events, &h.Active, &h.SecretEnc, &h.PrevSecretEnc, &h.PrevSecretUntil, &h.CreatedAt, &h.LastStatus)
}

func (r *ServiceWebhookRepository) Create(ctx context.Context, h *ServiceWebhook) error {
	return r.db.QueryRow(ctx,
		`INSERT INTO service_webhooks (organization_id, eeg_id, url, events, active, secret_enc)
		 SELECT $1, $2, $3, $4, $5, $6
		 WHERE $2::uuid IS NULL OR EXISTS (SELECT 1 FROM eegs WHERE id = $2 AND organization_id = $1)
		 RETURNING id, created_at`,
		h.OrganizationID, h.EegID, h.URL, h.Events, h.Active, h.SecretEnc).Scan(&h.ID, &h.CreatedAt)
}

func (r *ServiceWebhookRepository) ListByOrg(ctx context.Context, orgID uuid.UUID) ([]ServiceWebhook, error) {
	rows, err := r.db.Query(ctx, `SELECT `+hookCols+` FROM service_webhooks w WHERE w.organization_id = $1 ORDER BY w.created_at`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServiceWebhook
	for rows.Next() {
		var h ServiceWebhook
		if err := scanHook(rows, &h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *ServiceWebhookRepository) Get(ctx context.Context, orgID, id uuid.UUID) (*ServiceWebhook, error) {
	var h ServiceWebhook
	err := scanHook(r.db.QueryRow(ctx, `SELECT `+hookCols+` FROM service_webhooks w WHERE w.id = $1 AND w.organization_id = $2`, id, orgID), &h)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &h, err
}

func (r *ServiceWebhookRepository) Update(ctx context.Context, h *ServiceWebhook) error {
	_, err := r.db.Exec(ctx, `UPDATE service_webhooks SET url = $3, events = $4, active = $5 WHERE id = $1 AND organization_id = $2`,
		h.ID, h.OrganizationID, h.URL, h.Events, h.Active)
	return err
}

func (r *ServiceWebhookRepository) Delete(ctx context.Context, orgID, id uuid.UUID) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM service_webhooks WHERE id = $1 AND organization_id = $2`, id, orgID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// RotateSecret setzt ein neues Secret; das bisherige bleibt bis validUntil zusätzlich gültig.
func (r *ServiceWebhookRepository) RotateSecret(ctx context.Context, orgID, id uuid.UUID, newEnc string, validUntil time.Time) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE service_webhooks SET prev_secret_enc = secret_enc, prev_secret_until = $4, secret_enc = $3 WHERE id = $1 AND organization_id = $2`,
		id, orgID, newEnc, validUntil)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// MatchingForEvent liefert die aktiven Endpunkte der Organisation, die das Ereignis für diese EEG abonniert haben.
func (r *ServiceWebhookRepository) MatchingForEvent(ctx context.Context, orgID, eegID uuid.UUID, event string) ([]ServiceWebhook, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+hookCols+` FROM service_webhooks w
		 WHERE w.organization_id = $1 AND w.active AND (w.eeg_id IS NULL OR w.eeg_id = $2) AND $3 = ANY(w.events)`, orgID, eegID, event)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServiceWebhook
	for rows.Next() {
		var h ServiceWebhook
		if err := scanHook(rows, &h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *ServiceWebhookRepository) EnqueueDelivery(ctx context.Context, d *WebhookDelivery) error {
	return r.db.QueryRow(ctx,
		`INSERT INTO service_webhook_deliveries (webhook_id, event_id, eeg_id, event, payload, next_attempt_at)
		 VALUES ($1, $2, $3, $4, $5, now()) RETURNING id, created_at`,
		d.WebhookID, d.EventID, d.EegID, d.Event, d.Payload).Scan(&d.ID, &d.CreatedAt)
}

// ClaimDue nimmt fällige Zustellungen (SKIP LOCKED) und verschiebt next_attempt_at kurz nach hinten, damit sie
// nicht doppelt bearbeitet werden, falls der Prozess währenddessen stirbt.
func (r *ServiceWebhookRepository) ClaimDue(ctx context.Context, limit int) ([]WebhookDelivery, error) {
	rows, err := r.db.Query(ctx, `
		UPDATE service_webhook_deliveries SET next_attempt_at = now() + interval '2 minutes'
		WHERE id IN (SELECT id FROM service_webhook_deliveries WHERE status = 'pending' AND next_attempt_at <= now()
		             ORDER BY next_attempt_at FOR UPDATE SKIP LOCKED LIMIT $1)
		RETURNING id, webhook_id, event_id, eeg_id, event, payload, attempt, status, http_status, error, next_attempt_at, created_at, delivered_at`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebhookDelivery
	for rows.Next() {
		var d WebhookDelivery
		if err := rows.Scan(&d.ID, &d.WebhookID, &d.EventID, &d.EegID, &d.Event, &d.Payload, &d.Attempt, &d.Status, &d.HTTPStatus, &d.Error, &d.NextAttemptAt, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetHookByID lädt einen Endpunkt ohne Organisationsprüfung (nur für den Dispatcher).
func (r *ServiceWebhookRepository) GetHookByID(ctx context.Context, id uuid.UUID) (*ServiceWebhook, error) {
	var h ServiceWebhook
	err := scanHook(r.db.QueryRow(ctx, `SELECT `+hookCols+` FROM service_webhooks w WHERE w.id = $1`, id), &h)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &h, err
}

// MarkAttempt speichert das Ergebnis eines Versuchs: delivered, erneut pending (next) oder failed (next == nil).
func (r *ServiceWebhookRepository) MarkAttempt(ctx context.Context, id uuid.UUID, attempt int, status string, httpStatus *int, errMsg string, next *time.Time) error {
	_, err := r.db.Exec(ctx,
		`UPDATE service_webhook_deliveries SET attempt = $2, status = $3, http_status = $4, error = $5, next_attempt_at = $6,
		        delivered_at = CASE WHEN $3 = 'delivered' THEN now() ELSE delivered_at END WHERE id = $1`,
		id, attempt, status, httpStatus, errMsg, next)
	return err
}

func (r *ServiceWebhookRepository) ListDeliveries(ctx context.Context, webhookID uuid.UUID, limit int) ([]WebhookDelivery, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, webhook_id, event_id, eeg_id, event, payload, attempt, status, http_status, error, next_attempt_at, created_at, delivered_at
		 FROM service_webhook_deliveries WHERE webhook_id = $1 AND created_at > now() - interval '30 days' ORDER BY created_at DESC LIMIT $2`, webhookID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebhookDelivery
	for rows.Next() {
		var d WebhookDelivery
		if err := rows.Scan(&d.ID, &d.WebhookID, &d.EventID, &d.EegID, &d.Event, &d.Payload, &d.Attempt, &d.Status, &d.HTTPStatus, &d.Error, &d.NextAttemptAt, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Requeue stellt eine Zustellung des Endpunkts sofort neu zu (Redelivery).
func (r *ServiceWebhookRepository) Requeue(ctx context.Context, webhookID, deliveryID uuid.UUID) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE service_webhook_deliveries SET status = 'pending', attempt = 0, next_attempt_at = now(), error = '' WHERE id = $1 AND webhook_id = $2`,
		deliveryID, webhookID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// PurgeOld löscht Zustellprotokolle, die älter als 30 Tage sind.
func (r *ServiceWebhookRepository) PurgeOld(ctx context.Context) {
	_, _ = r.db.Exec(ctx, `DELETE FROM service_webhook_deliveries WHERE created_at < now() - interval '30 days' AND status <> 'pending'`)
}

// OrganizationOf liefert die Organisation einer EEG (für Ereignisse aus dem Job-Worker).
func (r *EEGRepository) OrganizationOf(ctx context.Context, eegID uuid.UUID) (uuid.UUID, error) {
	var org uuid.UUID
	err := r.db.QueryRow(ctx, `SELECT organization_id FROM eegs WHERE id = $1`, eegID).Scan(&org)
	return org, err
}
