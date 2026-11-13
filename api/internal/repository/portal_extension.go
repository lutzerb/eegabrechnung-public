package repository

// Portal-Erweiterungen je EEG (portal_extensions). Der Signaturschlüssel liegt
// verschlüsselt in secret_enc; er wird nur beim Anlegen und Erneuern im Klartext
// zurückgegeben und sonst nur intern zum Signieren der Mitglieds-Tokens gelesen.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrPortalExtensionNotFound: keine Erweiterung mit dieser ID in dieser EEG.
var ErrPortalExtensionNotFound = errors.New("portal extension not found")

// PortalExtension ist ein zusätzlicher Tab im Mitgliederportal.
type PortalExtension struct {
	ID    uuid.UUID `json:"id"`
	EegID uuid.UUID `json:"eeg_id"`
	Title string    `json:"title"`
	URL   string    `json:"url"`
	// MemberNumbers: nil = alle Mitglieder, sonst nur diese Mitgliedsnummern.
	MemberNumbers []string  `json:"member_numbers"`
	SortOrder     int       `json:"sort_order"`
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

const portalExtensionCols = `id, eeg_id, title, url, member_numbers, sort_order, enabled, created_at, updated_at`

func scanPortalExtension(row pgx.Row) (*PortalExtension, error) {
	var e PortalExtension
	if err := row.Scan(&e.ID, &e.EegID, &e.Title, &e.URL, &e.MemberNumbers, &e.SortOrder, &e.Enabled,
		&e.CreatedAt, &e.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPortalExtensionNotFound
		}
		return nil, err
	}
	return &e, nil
}

// ListPortalExtensions liefert alle Erweiterungen der EEG in Anzeigereihenfolge.
func (r *EEGRepository) ListPortalExtensions(ctx context.Context, eegID uuid.UUID) ([]PortalExtension, error) {
	rows, err := r.db.Query(ctx, `SELECT `+portalExtensionCols+` FROM portal_extensions
		WHERE eeg_id = $1 ORDER BY sort_order, created_at, id`, eegID)
	if err != nil {
		return nil, fmt.Errorf("query portal extensions: %w", err)
	}
	defer rows.Close()
	out := []PortalExtension{}
	for rows.Next() {
		e, err := scanPortalExtension(rows)
		if err != nil {
			return nil, fmt.Errorf("scan portal extension: %w", err)
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetPortalExtension liefert eine Erweiterung der EEG.
func (r *EEGRepository) GetPortalExtension(ctx context.Context, eegID, id uuid.UUID) (*PortalExtension, error) {
	return scanPortalExtension(r.db.QueryRow(ctx, `SELECT `+portalExtensionCols+` FROM portal_extensions
		WHERE eeg_id = $1 AND id = $2`, eegID, id))
}

// CreatePortalExtension legt eine Erweiterung mit dem gegebenen Schlüssel an.
func (r *EEGRepository) CreatePortalExtension(ctx context.Context, e PortalExtension, secret string) (*PortalExtension, error) {
	if len(r.encKey) == 0 {
		return nil, errors.New("credential encryption key not set")
	}
	enc, err := r.encrypt(secret)
	if err != nil {
		return nil, fmt.Errorf("encrypt portal extension secret: %w", err)
	}
	return scanPortalExtension(r.db.QueryRow(ctx, `INSERT INTO portal_extensions
		(eeg_id, title, url, secret_enc, member_numbers, sort_order, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+portalExtensionCols,
		e.EegID, e.Title, e.URL, enc, e.MemberNumbers, e.SortOrder, e.Enabled))
}

// UpdatePortalExtension ändert Titel, Adresse, Freigabe, Reihenfolge und Schalter. Die Zeile wird
// gesperrt, bevor keyFor mit der gespeicherten Adresse aufgerufen wird: Ob ein neuer
// Signaturschlüssel nötig ist ("" = nein), wird so gegen den wirklich gespeicherten Stand
// entschieden und nicht gegen einen veralteten Lesestand, und der Schlüsselwechsel passiert im
// selben Schritt wie der Adresswechsel. Der neue Schlüssel wird im Klartext zurückgegeben.
func (r *EEGRepository) UpdatePortalExtension(ctx context.Context, e PortalExtension, keyFor func(oldURL string) (string, error)) (*PortalExtension, string, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("begin portal extension update: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var oldURL string
	err = tx.QueryRow(ctx, `SELECT url FROM portal_extensions WHERE eeg_id = $1 AND id = $2 FOR UPDATE`,
		e.EegID, e.ID).Scan(&oldURL)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrPortalExtensionNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("lock portal extension: %w", err)
	}
	secret, err := keyFor(oldURL)
	if err != nil {
		return nil, "", err
	}
	enc := ""
	if secret != "" {
		if len(r.encKey) == 0 {
			return nil, "", errors.New("credential encryption key not set")
		}
		if enc, err = r.encrypt(secret); err != nil {
			return nil, "", fmt.Errorf("encrypt portal extension secret: %w", err)
		}
	}
	updated, err := scanPortalExtension(tx.QueryRow(ctx, `UPDATE portal_extensions
		SET title = $3, url = $4, member_numbers = $5, sort_order = $6, enabled = $7,
			secret_enc = CASE WHEN $8 = '' THEN secret_enc ELSE $8 END, updated_at = now()
		WHERE eeg_id = $1 AND id = $2
		RETURNING `+portalExtensionCols,
		e.EegID, e.ID, e.Title, e.URL, e.MemberNumbers, e.SortOrder, e.Enabled, enc))
	if err != nil {
		return nil, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, "", fmt.Errorf("commit portal extension update: %w", err)
	}
	return updated, secret, nil
}

// ListMemberNumbers liefert die Mitgliedsnummern der EEG (ohne leere), für den Hinweis auf
// unbekannte Nummern in der Freigabe.
func (r *EEGRepository) ListMemberNumbers(ctx context.Context, eegID uuid.UUID) ([]string, error) {
	rows, err := r.db.Query(ctx, `SELECT mitglieds_nr FROM members WHERE eeg_id = $1 AND mitglieds_nr <> ''`, eegID)
	if err != nil {
		return nil, fmt.Errorf("query member numbers: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("scan member number: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SetPortalExtensionSecret ersetzt den Signaturschlüssel.
func (r *EEGRepository) SetPortalExtensionSecret(ctx context.Context, eegID, id uuid.UUID, secret string) error {
	if len(r.encKey) == 0 {
		return errors.New("credential encryption key not set")
	}
	enc, err := r.encrypt(secret)
	if err != nil {
		return fmt.Errorf("encrypt portal extension secret: %w", err)
	}
	tag, err := r.db.Exec(ctx, `UPDATE portal_extensions SET secret_enc = $3, updated_at = now()
		WHERE eeg_id = $1 AND id = $2`, eegID, id, enc)
	if err != nil {
		return fmt.Errorf("update portal extension secret: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPortalExtensionNotFound
	}
	return nil
}

// PortalExtensionSecret liefert den entschlüsselten Signaturschlüssel ("" = nicht lesbar).
func (r *EEGRepository) PortalExtensionSecret(ctx context.Context, eegID, id uuid.UUID) (string, error) {
	var enc string
	err := r.db.QueryRow(ctx, `SELECT secret_enc FROM portal_extensions WHERE eeg_id = $1 AND id = $2`,
		eegID, id).Scan(&enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrPortalExtensionNotFound
	}
	if err != nil {
		return "", fmt.Errorf("query portal extension secret: %w", err)
	}
	return r.decrypt(enc), nil
}

// DeletePortalExtension entfernt eine Erweiterung.
func (r *EEGRepository) DeletePortalExtension(ctx context.Context, eegID, id uuid.UUID) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM portal_extensions WHERE eeg_id = $1 AND id = $2`, eegID, id)
	if err != nil {
		return fmt.Errorf("delete portal extension: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPortalExtensionNotFound
	}
	return nil
}
