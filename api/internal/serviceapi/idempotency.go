package serviceapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	maxBodyBytes      = 32 << 20 // Obergrenze für Request-Bodies der Service-API
	maxIdempotencyKey = 100
)

// IdempotencyStore speichert Idempotency-Keys (repository.IdempotencyRepository).
type IdempotencyStore interface {
	Begin(ctx context.Context, apiKeyID uuid.UUID, key, requestHash string) (inserted bool, rec *repository.IdempotencyRecord, err error)
	Complete(ctx context.Context, apiKeyID uuid.UUID, key string, code int, contentType string, body []byte) error
	Release(ctx context.Context, apiKeyID uuid.UUID, key string)
}

// idempotency wertet den Header Idempotency-Key bei schreibenden Methoden aus: Wiederholung mit
// gleichem Body liefert die gespeicherte Antwort, anderer Body zum selben Key → 422, parallele
// Wiederholung während der Bearbeitung → 409. Ohne Header läuft die Anfrage normal.
func (d *Deps) idempotency(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		if key == "" || (r.Method != http.MethodPost && r.Method != http.MethodPut &&
			r.Method != http.MethodPatch && r.Method != http.MethodDelete) {
			next.ServeHTTP(w, r)
			return
		}
		p := PrincipalFrom(r.Context())
		if p == nil {
			WriteProblem(w, r, http.StatusUnauthorized, CodeUnauthorized, "Nicht authentifiziert", "")
			return
		}
		if len(key) > maxIdempotencyKey {
			WriteValidation(w, r, []FieldError{{Field: "Idempotency-Key", Message: "höchstens 100 Zeichen"}})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				WriteProblem(w, r, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Anfrage zu groß", "")
			} else {
				WriteProblem(w, r, http.StatusBadRequest, CodeValidationFailed, "Body nicht lesbar", "")
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		hash := requestHash(r, body)

		inserted, rec, err := d.Idem.Begin(r.Context(), p.Key.ID, key, hash)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
			return
		}
		if !inserted {
			switch {
			case rec.RequestHash != hash:
				WriteProblem(w, r, http.StatusUnprocessableEntity, CodeIdempotencyConflict,
					"Idempotency-Key bereits mit anderer Anfrage verwendet", "")
			case !rec.Completed:
				WriteProblem(w, r, http.StatusConflict, CodeConflict,
					"Anfrage mit diesem Idempotency-Key wird noch bearbeitet", "")
			default:
				if rec.ResponseType != "" {
					w.Header().Set("Content-Type", rec.ResponseType)
				}
				w.Header().Set("Idempotent-Replayed", "true")
				w.WriteHeader(rec.ResponseCode)
				_, _ = w.Write(rec.ResponseBody)
			}
			return
		}

		rc := newRecorder(w)
		next.ServeHTTP(rc, r)
		// Bei 5xx oder zu großer Antwort nicht speichern: der Client soll sicher wiederholen können.
		if rc.status >= 500 || rc.overflow {
			d.Idem.Release(r.Context(), p.Key.ID, key)
			return
		}
		_ = d.Idem.Complete(r.Context(), p.Key.ID, key, rc.status, rc.Header().Get("Content-Type"), rc.body.Bytes())
	})
}

func requestHash(r *http.Request, body []byte) string {
	h := sha256.New()
	h.Write([]byte(r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery + "\n"))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}
