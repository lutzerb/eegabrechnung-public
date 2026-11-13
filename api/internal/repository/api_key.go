package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// APIKey ist ein Service-API-Schlüssel. Der Klartext wird nur bei der Erzeugung
// einmalig ausgegeben; gespeichert ist ausschließlich der SHA-256-Hash.
type APIKey struct {
	ID              uuid.UUID  `json:"id"`
	OrganizationID  uuid.UUID  `json:"organization_id"`
	EegID           *uuid.UUID `json:"eeg_id,omitempty"` // nil = alle EEGs der Organisation
	Name            string     `json:"name"`
	KeyPrefix       string     `json:"key_prefix"`
	Scopes          []string   `json:"scopes"`
	RateLimitPerMin int        `json:"rate_limit_per_min"`
	CreatedAt       time.Time  `json:"created_at"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
}

// ErrAPIKeyNotFound: kein (aktiver) Schlüssel mit diesem Hash bzw. dieser ID.
var ErrAPIKeyNotFound = errors.New("api key not found")

type APIKeyRepository struct {
	db *pgxpool.Pool
}

func NewAPIKeyRepository(db *pgxpool.Pool) *APIKeyRepository {
	return &APIKeyRepository{db: db}
}

const apiKeyCols = `id, organization_id, eeg_id, name, key_prefix, scopes, rate_limit_per_min,
	created_at, last_used_at, expires_at, revoked_at`

func scanAPIKey(row pgx.Row, k *APIKey) error {
	return row.Scan(&k.ID, &k.OrganizationID, &k.EegID, &k.Name, &k.KeyPrefix, &k.Scopes,
		&k.RateLimitPerMin, &k.CreatedAt, &k.LastUsedAt, &k.ExpiresAt, &k.RevokedAt)
}

// Create speichert einen neuen Schlüssel (nur den Hash). Ist k.EegID gesetzt, muss die EEG
// zur Organisation gehören.
func (r *APIKeyRepository) Create(ctx context.Context, k *APIKey, keyHash string) error {
	if k.RateLimitPerMin <= 0 {
		k.RateLimitPerMin = 600
	}
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	q := `INSERT INTO api_keys (organization_id, eeg_id, name, key_prefix, key_hash, scopes, rate_limit_per_min, expires_at)
	      SELECT $1, $2, $3, $4, $5, $6, $7, $8
	      WHERE $2::uuid IS NULL OR EXISTS (SELECT 1 FROM eegs WHERE id = $2 AND organization_id = $1)
	      RETURNING ` + apiKeyCols
	err := scanAPIKey(r.db.QueryRow(ctx, q, k.OrganizationID, k.EegID, k.Name, k.KeyPrefix, keyHash,
		k.Scopes, k.RateLimitPerMin, k.ExpiresAt), k)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("EEG gehört nicht zur Organisation")
	}
	return err
}

// GetActiveByHash liefert den Schlüssel zum Hash, sofern nicht widerrufen und nicht abgelaufen.
func (r *APIKeyRepository) GetActiveByHash(ctx context.Context, keyHash string) (*APIKey, error) {
	q := `SELECT ` + apiKeyCols + ` FROM api_keys
	      WHERE key_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`
	var k APIKey
	if err := scanAPIKey(r.db.QueryRow(ctx, q, keyHash), &k); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAPIKeyNotFound
		}
		return nil, err
	}
	return &k, nil
}

// TouchLastUsed setzt last_used_at, höchstens einmal pro Minute und Schlüssel (kein Schreib-Hotspot).
func (r *APIKeyRepository) TouchLastUsed(ctx context.Context, id uuid.UUID) {
	_, _ = r.db.Exec(ctx,
		`UPDATE api_keys SET last_used_at = now()
		 WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, id)
}

// ListByOrg listet alle Schlüssel der Organisation (auch widerrufene), neueste zuerst.
func (r *APIKeyRepository) ListByOrg(ctx context.Context, orgID uuid.UUID) ([]APIKey, error) {
	rows, err := r.db.Query(ctx, `SELECT `+apiKeyCols+` FROM api_keys WHERE organization_id = $1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []APIKey
	for rows.Next() {
		var k APIKey
		if err := scanAPIKey(rows, &k); err != nil {
			return nil, err
		}
		list = append(list, k)
	}
	return list, rows.Err()
}

// Revoke widerruft einen Schlüssel der Organisation (idempotent).
func (r *APIKeyRepository) Revoke(ctx context.Context, orgID, id uuid.UUID) error {
	cmd, err := r.db.Exec(ctx,
		`UPDATE api_keys SET revoked_at = COALESCE(revoked_at, now()) WHERE id = $1 AND organization_id = $2`, id, orgID)
	if err != nil {
		return err
	}
	if cmd.RowsAffected() == 0 {
		return ErrAPIKeyNotFound
	}
	return nil
}

// ---- Idempotenz ----

// IdempotencyRecord ist der gespeicherte Zustand eines Idempotency-Keys.
type IdempotencyRecord struct {
	RequestHash  string
	Completed    bool
	ResponseCode int
	ResponseType string
	ResponseBody []byte
}

type IdempotencyRepository struct {
	db *pgxpool.Pool
}

func NewIdempotencyRepository(db *pgxpool.Pool) *IdempotencyRepository {
	return &IdempotencyRepository{db: db}
}

// Begin reserviert den Key. inserted=true: neuer Key, Anfrage wird bearbeitet.
// inserted=false: der Key existiert; rec beschreibt den vorhandenen Stand.
// Einträge älter als 24 h gelten als abgelaufen und werden vorher entfernt.
func (r *IdempotencyRepository) Begin(ctx context.Context, apiKeyID uuid.UUID, key, requestHash string) (inserted bool, rec *IdempotencyRecord, err error) {
	if _, err := r.db.Exec(ctx,
		`DELETE FROM idempotency_keys WHERE api_key_id = $1 AND idem_key = $2 AND created_at < now() - interval '24 hours'`,
		apiKeyID, key); err != nil {
		return false, nil, err
	}
	cmd, err := r.db.Exec(ctx,
		`INSERT INTO idempotency_keys (api_key_id, idem_key, request_hash) VALUES ($1, $2, $3)
		 ON CONFLICT DO NOTHING`, apiKeyID, key, requestHash)
	if err != nil {
		return false, nil, err
	}
	if cmd.RowsAffected() == 1 {
		return true, nil, nil
	}
	var rec2 IdempotencyRecord
	var status string
	var code *int
	var typ *string
	err = r.db.QueryRow(ctx,
		`SELECT request_hash, status, response_code, response_type, response_body
		 FROM idempotency_keys WHERE api_key_id = $1 AND idem_key = $2`, apiKeyID, key,
	).Scan(&rec2.RequestHash, &status, &code, &typ, &rec2.ResponseBody)
	if err != nil {
		return false, nil, err
	}
	rec2.Completed = status == "completed"
	if code != nil {
		rec2.ResponseCode = *code
	}
	if typ != nil {
		rec2.ResponseType = *typ
	}
	return false, &rec2, nil
}

// Complete speichert die Antwort zum Key.
func (r *IdempotencyRepository) Complete(ctx context.Context, apiKeyID uuid.UUID, key string, code int, contentType string, body []byte) error {
	_, err := r.db.Exec(ctx,
		`UPDATE idempotency_keys SET status = 'completed', response_code = $3, response_type = $4, response_body = $5
		 WHERE api_key_id = $1 AND idem_key = $2`, apiKeyID, key, code, contentType, body)
	return err
}

// Release gibt den Key wieder frei (z. B. nach 5xx, damit ein Retry nicht ewig "in Bearbeitung" sieht).
func (r *IdempotencyRepository) Release(ctx context.Context, apiKeyID uuid.UUID, key string) {
	_, _ = r.db.Exec(ctx, `DELETE FROM idempotency_keys WHERE api_key_id = $1 AND idem_key = $2 AND status = 'in_progress'`, apiKeyID, key)
}

// ---- Audit ----

type ServiceAuditRepository struct {
	db *pgxpool.Pool
}

func NewServiceAuditRepository(db *pgxpool.Pool) *ServiceAuditRepository {
	return &ServiceAuditRepository{db: db}
}

func (r *ServiceAuditRepository) Log(ctx context.Context, apiKeyID, orgID uuid.UUID, eegID *uuid.UUID, method, path string, status int, requestID string) {
	_, _ = r.db.Exec(ctx,
		`INSERT INTO service_audit_log (api_key_id, organization_id, eeg_id, method, path, status, request_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`, apiKeyID, orgID, eegID, method, path, status, requestID)
}
