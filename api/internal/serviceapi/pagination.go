package serviceapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
)

const (
	defaultPageLimit = 100
	maxPageLimit     = 500
)

// Cursor ist ein Keyset-Cursor auf (created_at, id).
type Cursor struct {
	T  time.Time `json:"t"`
	ID uuid.UUID `json:"id"`
}

// EncodeCursor serialisiert den Cursor als opaken String.
func EncodeCursor(c Cursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeCursor parst einen von EncodeCursor erzeugten String.
func DecodeCursor(s string) (Cursor, error) {
	var c Cursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// PageParams sind die geprüften Pagination-Parameter einer Anfrage.
type PageParams struct {
	Limit  int
	Cursor *Cursor
}

// ParsePage liest limit/cursor aus der Query. Bei ungültigen Werten wird ein 422 geschrieben (ok=false).
func ParsePage(w http.ResponseWriter, r *http.Request) (PageParams, bool) {
	p := PageParams{Limit: defaultPageLimit}
	q := r.URL.Query()
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxPageLimit {
			WriteValidation(w, r, []FieldError{{Field: "limit", Message: "muss zwischen 1 und 500 liegen"}})
			return p, false
		}
		p.Limit = n
	}
	if s := q.Get("cursor"); s != "" {
		c, err := DecodeCursor(s)
		if err != nil {
			WriteValidation(w, r, []FieldError{{Field: "cursor", Message: "ungültiger Cursor"}})
			return p, false
		}
		p.Cursor = &c
	}
	return p, true
}

// Page ist die Hülle für Listenantworten.
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}
