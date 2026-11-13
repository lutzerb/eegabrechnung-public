package repository

// Angebundene App-Backends je Organisation (app_backends). Vom API-Schlüssel liegt nur
// der SHA-256-Hex vor; der Rückruf-Schlüssel ist mit CREDENTIAL_ENCRYPTION_KEY
// verschlüsselt und verlässt die API nie.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lutzerb/eegabrechnung/internal/crypto"
)

// ErrAppBackendNotFound: kein (aktives) App-Backend mit dieser ID in der Organisation.
var ErrAppBackendNotFound = errors.New("app backend not found")

// AppBackend is a connected app backend of an organization.
type AppBackend struct {
	ID               uuid.UUID  `json:"id"`
	OrganizationID   uuid.UUID  `json:"organization_id"`
	Name             string     `json:"name"`
	CallbackBaseURL  string     `json:"callback_base_url"`
	HasCallbackToken bool       `json:"has_callback_token"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	RevokedAt        *time.Time `json:"revoked_at"`
}

type AppBackendRepository struct {
	db     *pgxpool.Pool
	encKey []byte
}

func NewAppBackendRepository(db *pgxpool.Pool, encKey []byte) *AppBackendRepository {
	return &AppBackendRepository{db: db, encKey: encKey}
}

const appBackendCols = `id, organization_id, name, callback_base_url, callback_token_enc <> '', created_at, updated_at, revoked_at`

func scanAppBackend(row pgx.Row) (*AppBackend, error) {
	var b AppBackend
	if err := row.Scan(&b.ID, &b.OrganizationID, &b.Name, &b.CallbackBaseURL, &b.HasCallbackToken,
		&b.CreatedAt, &b.UpdatedAt, &b.RevokedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAppBackendNotFound
		}
		return nil, err
	}
	return &b, nil
}

func (r *AppBackendRepository) encryptToken(t string) (string, error) {
	if t == "" {
		return "", nil
	}
	if len(r.encKey) == 0 {
		return "", errors.New("credential encryption key not set")
	}
	return crypto.Encrypt(r.encKey, t)
}

// List returns all app backends of the organization, revoked ones included, newest first.
func (r *AppBackendRepository) List(ctx context.Context, orgID uuid.UUID) ([]AppBackend, error) {
	rows, err := r.db.Query(ctx, `SELECT `+appBackendCols+` FROM app_backends
		WHERE organization_id = $1 ORDER BY revoked_at IS NOT NULL, created_at DESC`, orgID)
	if err != nil {
		return nil, fmt.Errorf("query app backends: %w", err)
	}
	defer rows.Close()
	out := []AppBackend{}
	for rows.Next() {
		b, err := scanAppBackend(rows)
		if err != nil {
			return nil, fmt.Errorf("scan app backend: %w", err)
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// Create stores a new app backend with the hash of its API key.
func (r *AppBackendRepository) Create(ctx context.Context, orgID uuid.UUID, name, keyHash, callbackURL, callbackToken string) (*AppBackend, error) {
	enc, err := r.encryptToken(callbackToken)
	if err != nil {
		return nil, fmt.Errorf("encrypt callback token: %w", err)
	}
	return scanAppBackend(r.db.QueryRow(ctx, `INSERT INTO app_backends
		(organization_id, name, api_key_hash, callback_base_url, callback_token_enc)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+appBackendCols,
		orgID, name, keyHash, callbackURL, enc))
}

// Update changes name and callback address of an active backend; callbackToken nil
// keeps the stored token, "" removes it.
func (r *AppBackendRepository) Update(ctx context.Context, orgID, id uuid.UUID, name string, callbackURL *string, callbackToken *string) (*AppBackend, error) {
	if callbackToken == nil {
		return scanAppBackend(r.db.QueryRow(ctx, `UPDATE app_backends
			SET name = $3, callback_base_url = COALESCE($4, callback_base_url), updated_at = now()
			WHERE organization_id = $1 AND id = $2 AND revoked_at IS NULL
			RETURNING `+appBackendCols, orgID, id, name, callbackURL))
	}
	enc, err := r.encryptToken(*callbackToken)
	if err != nil {
		return nil, fmt.Errorf("encrypt callback token: %w", err)
	}
	return scanAppBackend(r.db.QueryRow(ctx, `UPDATE app_backends
		SET name = $3, callback_base_url = COALESCE($4, callback_base_url), callback_token_enc = $5, updated_at = now()
		WHERE organization_id = $1 AND id = $2 AND revoked_at IS NULL
		RETURNING `+appBackendCols, orgID, id, name, callbackURL, enc))
}

// SetKeyHash replaces the API key of an active backend; the old key stops working at once.
func (r *AppBackendRepository) SetKeyHash(ctx context.Context, orgID, id uuid.UUID, keyHash string) error {
	tag, err := r.db.Exec(ctx, `UPDATE app_backends SET api_key_hash = $3, updated_at = now()
		WHERE organization_id = $1 AND id = $2 AND revoked_at IS NULL`, orgID, id, keyHash)
	if err != nil {
		return fmt.Errorf("update app backend key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAppBackendNotFound
	}
	return nil
}

// Revoke disables a backend for good.
func (r *AppBackendRepository) Revoke(ctx context.Context, orgID, id uuid.UUID) error {
	tag, err := r.db.Exec(ctx, `UPDATE app_backends SET revoked_at = now(), updated_at = now()
		WHERE organization_id = $1 AND id = $2 AND revoked_at IS NULL`, orgID, id)
	if err != nil {
		return fmt.Errorf("revoke app backend: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAppBackendNotFound
	}
	return nil
}

// FindActiveByKeyHash returns the active backend for an API key hash.
func (r *AppBackendRepository) FindActiveByKeyHash(ctx context.Context, keyHash string) (*AppBackend, error) {
	return scanAppBackend(r.db.QueryRow(ctx, `SELECT `+appBackendCols+` FROM app_backends
		WHERE api_key_hash = $1 AND revoked_at IS NULL`, keyHash))
}

// HasActive reports whether the organization has at least one active backend.
func (r *AppBackendRepository) HasActive(ctx context.Context, orgID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app_backends
		WHERE organization_id = $1 AND revoked_at IS NULL)`, orgID).Scan(&ok)
	return ok, err
}

// AppBackendCallback is where and with which token the core calls an app backend back.
type AppBackendCallback struct {
	BackendID uuid.UUID
	BaseURL   string
	Token     string
}

// ActiveCallback returns the callback of the organization's newest active backend
// that has both a callback address and token. ErrAppBackendNotFound if there is none.
func (r *AppBackendRepository) ActiveCallback(ctx context.Context, orgID uuid.UUID) (*AppBackendCallback, error) {
	var (
		cb  AppBackendCallback
		enc string
	)
	err := r.db.QueryRow(ctx, `SELECT id, callback_base_url, callback_token_enc FROM app_backends
		WHERE organization_id = $1 AND revoked_at IS NULL
		  AND callback_base_url <> '' AND callback_token_enc <> ''
		ORDER BY created_at DESC LIMIT 1`, orgID).Scan(&cb.BackendID, &cb.BaseURL, &enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrAppBackendNotFound
	}
	if err != nil {
		return nil, err
	}
	if len(r.encKey) == 0 {
		return nil, errors.New("credential encryption key not set")
	}
	tok, err := crypto.Decrypt(r.encKey, enc)
	if err != nil || tok == "" {
		return nil, fmt.Errorf("decrypt callback token: %w", err)
	}
	cb.Token = tok
	return &cb, nil
}
