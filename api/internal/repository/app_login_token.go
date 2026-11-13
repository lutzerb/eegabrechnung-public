package repository

// Einmalige Anmeldenachweise für eine Mitglieder-App (app_login_tokens). Gespeichert
// wird nur der SHA-256-Hex von Token und Kurzcode.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// CreateAppLoginToken stores a login token for a member. codeHash may be empty (no
// short code); source is qr, email or password. A new qr token ends the member's other
// still valid qr tokens in the same statement, so only the code shown last works.
func (r *MemberPortalRepository) CreateAppLoginToken(ctx context.Context, tokenHash, codeHash string, memberID uuid.UUID, source string, ttl time.Duration) error {
	var code any
	if codeHash != "" {
		code = codeHash
	}
	_, err := r.db.Exec(ctx, `WITH replaced AS (
			UPDATE app_login_tokens SET expires_at = now()
			WHERE $4 = 'qr' AND member_id = $3 AND source = 'qr' AND expires_at > now()
		)
		INSERT INTO app_login_tokens (token_hash, code_hash, member_id, source, expires_at)
		VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5))`,
		tokenHash, code, memberID, source, ttl.Seconds())
	if err != nil {
		return fmt.Errorf("insert app login token: %w", err)
	}
	return nil
}

// IsAppLoginCodeCollision reports whether err is a unique violation on the short code
// (SQLSTATE 23505 on the unique index of code_hash), the only error worth a retry. The index
// name is matched loosely because a table taken over from the fork may name it differently.
func IsAppLoginCodeCollision(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "code_hash")
}

// DeleteExpiredAppLoginTokens removes tokens whose validity ended more than a day ago.
func (r *MemberPortalRepository) DeleteExpiredAppLoginTokens(ctx context.Context) (int64, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM app_login_tokens WHERE expires_at < now() - interval '1 day'`)
	if err != nil {
		return 0, fmt.Errorf("delete expired app login tokens: %w", err)
	}
	return tag.RowsAffected(), nil
}

// AppLoginTokenMatch is a valid (not yet expired) login token with its member's EEG and organization.
type AppLoginTokenMatch struct {
	MemberID       uuid.UUID
	EegID          uuid.UUID
	OrganizationID uuid.UUID
	Source         string
	ExpiresAt      time.Time
}

// FindValidAppLoginToken looks a token up by the hash of the raw token or, if
// byCode, by the hash of the normalized short code, without consuming it. Expired and
// already used tokens are not found. Used to log attempts from another organization.
func (r *MemberPortalRepository) FindValidAppLoginToken(ctx context.Context, hash string, byCode bool) (*AppLoginTokenMatch, error) {
	col := "t.token_hash"
	if byCode {
		col = "t.code_hash"
	}
	var m AppLoginTokenMatch
	err := r.db.QueryRow(ctx, `SELECT t.member_id, mb.eeg_id, e.organization_id, t.source, t.expires_at
		FROM app_login_tokens t
		JOIN members mb ON mb.id = t.member_id
		JOIN eegs e ON e.id = mb.eeg_id
		WHERE `+col+` = $1 AND t.expires_at > now() AND t.consumed_at IS NULL`, hash).
		Scan(&m.MemberID, &m.EegID, &m.OrganizationID, &m.Source, &m.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// ConsumeAppLoginToken resolves a token once: in one statement it sets consumed_at on a
// valid, unused token of a member of this organization who has not left (status other
// than INACTIVE). pgx.ErrNoRows if there is none.
func (r *MemberPortalRepository) ConsumeAppLoginToken(ctx context.Context, hash string, byCode bool, organizationID uuid.UUID) (*AppLoginTokenMatch, error) {
	col := "t.token_hash"
	if byCode {
		col = "t.code_hash"
	}
	var m AppLoginTokenMatch
	err := r.db.QueryRow(ctx, `UPDATE app_login_tokens t SET consumed_at = now()
		FROM members mb JOIN eegs e ON e.id = mb.eeg_id
		WHERE mb.id = t.member_id AND `+col+` = $1 AND t.expires_at > now() AND t.consumed_at IS NULL
		  AND mb.status <> 'INACTIVE' AND e.organization_id = $2
		RETURNING t.member_id, mb.eeg_id, e.organization_id, t.source, t.expires_at`, hash, organizationID).
		Scan(&m.MemberID, &m.EegID, &m.OrganizationID, &m.Source, &m.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// DeleteAppLoginToken removes a token by the hash of the raw token.
func (r *MemberPortalRepository) DeleteAppLoginToken(ctx context.Context, tokenHash string) error {
	if _, err := r.db.Exec(ctx, `DELETE FROM app_login_tokens WHERE token_hash = $1`, tokenHash); err != nil {
		return fmt.Errorf("delete app login token: %w", err)
	}
	return nil
}
