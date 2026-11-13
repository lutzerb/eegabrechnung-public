package serviceapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

type ctxKey int

const principalKey ctxKey = 1

// Principal ist der authentifizierte Aufrufer (ein API-Schlüssel).
type Principal struct {
	Key *repository.APIKey
}

// PrincipalFrom liest den Aufrufer aus dem Request-Kontext (nil, wenn nicht authentifiziert).
func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey).(*Principal)
	return p
}

// HasScope meldet, ob der Schlüssel den Scope besitzt.
func (p *Principal) HasScope(scope string) bool {
	for _, s := range p.Key.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// AllowsEEG meldet, ob der Schlüssel auf diese EEG zugreifen darf (EEG-Bindung des Schlüssels).
func (p *Principal) AllowsEEG(eegID uuid.UUID) bool {
	return p.Key.EegID == nil || *p.Key.EegID == eegID
}

// KeyStore liest API-Schlüssel (repository.APIKeyRepository).
type KeyStore interface {
	GetActiveByHash(ctx context.Context, keyHash string) (*repository.APIKey, error)
	TouchLastUsed(ctx context.Context, id uuid.UUID)
}

// EEGStore liest EEGs organisationsgebunden (repository.EEGRepository).
type EEGStore interface {
	GetByID(ctx context.Context, id, orgID uuid.UUID) (*domain.EEG, error)
	List(ctx context.Context, orgID uuid.UUID) ([]domain.EEG, error)
}

// authenticate prüft X-API-Key, wendet das Rate-Limit pro Schlüssel an und legt den Principal in den Kontext.
func (d *Deps) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain := strings.TrimSpace(r.Header.Get("X-API-Key"))
		if plain == "" {
			w.Header().Set("WWW-Authenticate", "ApiKey")
			WriteProblem(w, r, http.StatusUnauthorized, CodeUnauthorized, "Nicht authentifiziert", "Header X-API-Key fehlt")
			return
		}
		key, err := d.Keys.GetActiveByHash(r.Context(), HashKey(plain))
		if err != nil {
			if errors.Is(err, repository.ErrAPIKeyNotFound) {
				w.Header().Set("WWW-Authenticate", "ApiKey")
				WriteProblem(w, r, http.StatusUnauthorized, CodeUnauthorized, "Nicht authentifiziert", "Ungültiger, widerrufener oder abgelaufener API-Schlüssel")
				return
			}
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
			return
		}
		ok, remaining, reset := d.limiter.allow(key.ID, key.RateLimitPerMin)
		w.Header().Set("RateLimit-Limit", strconv.Itoa(key.RateLimitPerMin))
		w.Header().Set("RateLimit-Remaining", strconv.Itoa(remaining))
		w.Header().Set("RateLimit-Reset", strconv.Itoa(reset))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(reset))
			WriteProblem(w, r, http.StatusTooManyRequests, CodeRateLimited, "Zu viele Anfragen", "Kontingent des Schlüssels ausgeschöpft")
			return
		}
		d.Keys.TouchLastUsed(r.Context(), key.ID)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, &Principal{Key: key})))
	})
}

// require verlangt einen Scope (403 forbidden, wenn er fehlt).
func require(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			if p == nil {
				WriteProblem(w, r, http.StatusUnauthorized, CodeUnauthorized, "Nicht authentifiziert", "")
				return
			}
			if !p.HasScope(scope) {
				WriteProblem(w, r, http.StatusForbidden, CodeForbidden, "Zugriff verweigert", "Scope "+scope+" erforderlich")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// eegFromRequest löst {eegId} auf. Gehört die EEG nicht zur Organisation des Schlüssels oder
// ist der Schlüssel an eine andere EEG gebunden, kommt immer 404 (keine Existenz-Auskunft).
func (d *Deps) eegFromRequest(w http.ResponseWriter, r *http.Request) (*domain.EEG, bool) {
	p := PrincipalFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "eegId"))
	if p == nil || err != nil || !p.AllowsEEG(id) {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "EEG nicht gefunden")
		return nil, false
	}
	eeg, err := d.EEGs.GetByID(r.Context(), id, p.Key.OrganizationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "EEG nicht gefunden")
		} else {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		}
		return nil, false
	}
	return eeg, true
}
