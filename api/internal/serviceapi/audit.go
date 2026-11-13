package serviceapi

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

// AuditStore schreibt das Audit-Log (repository.ServiceAuditRepository).
type AuditStore interface {
	Log(ctx context.Context, apiKeyID, orgID uuid.UUID, eegID *uuid.UUID, method, path string, status int, requestID string)
}

// UsageCounter zählt jeden authentifizierten Aufruf je Schlüssel/Tag/EEG (optional, vom AuditStore mitimplementiert).
type UsageCounter interface {
	CountUsage(ctx context.Context, apiKeyID uuid.UUID, eegID *uuid.UUID, write bool, status int)
}

// audit zählt jeden Aufruf je Schlüssel (Abrechnung) und protokolliert schreibende Aufrufe
// (alles außer GET/HEAD/OPTIONS) mit Schlüssel, EEG und Ergebnis.
func (d *Deps) audit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.Audit == nil {
			next.ServeHTTP(w, r)
			return
		}
		write := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		rc := newRecorder(w)
		next.ServeHTTP(rc, r)
		p := PrincipalFrom(r.Context())
		if p == nil {
			return
		}
		var eegID *uuid.UUID
		if id, err := uuid.Parse(chi.URLParam(r, "eegId")); err == nil {
			eegID = &id
		}
		// Kontext des Requests kann nach der Antwort abgebrochen sein → eigener Kontext.
		ctx := context.WithoutCancel(r.Context())
		if uc, ok := d.Audit.(UsageCounter); ok {
			uc.CountUsage(ctx, p.Key.ID, eegID, write, rc.status)
		}
		if !write {
			return
		}
		d.Audit.Log(ctx, p.Key.ID, p.Key.OrganizationID, eegID,
			r.Method, r.URL.Path, rc.status, middleware.GetReqID(r.Context()))
	})
}
