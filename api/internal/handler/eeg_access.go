package handler

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const eegRoutePrefix = "/api/v1/eegs/"

// EEGAccessGuard checks, for every /api/v1/eegs/{eegID}/... request, that the EEG belongs to the
// caller's organization and — for users that are not administrators — is assigned to them.
// Individual handlers used to do this themselves, and several only checked the organization
// (GetByID), so a restricted user reached EEGs they were not assigned to. Doing it once on the
// route prefix means a new handler cannot forget it. Must run after auth.Middleware.
func EEGAccessGuard(eegRepo *repository.EEGRepository) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Same path chi routes on.
			p := r.URL.RawPath
			if p == "" {
				p = r.URL.Path
			}
			rest, ok := strings.CutPrefix(p, eegRoutePrefix)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			idStr, _, _ := strings.Cut(rest, "/")
			eegID, err := uuid.Parse(idStr)
			if err != nil {
				// Not an EEG ID (e.g. /eegs/new-style helpers): the handler answers 400/404.
				next.ServeHTTP(w, r)
				return
			}
			claims := auth.ClaimsFromContext(r.Context())
			if claims == nil {
				jsonError(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var userID *uuid.UUID
			if claims.Role != "admin" {
				uid, err := uuid.Parse(claims.Subject)
				if err != nil {
					jsonError(w, "invalid token subject", http.StatusUnauthorized)
					return
				}
				userID = &uid
			}
			allowed, err := eegRepo.HasAccess(r.Context(), eegID, claims.OrganizationID, userID)
			if err != nil {
				slog.Error("EEG access check failed", "eeg_id", eegID, "error", err)
				jsonError(w, "internal error", http.StatusInternalServerError)
				return
			}
			if !allowed {
				jsonError(w, "EEG not found", http.StatusNotFound)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
