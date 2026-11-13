package auth

import (
	"context"
	"net/http"
	"strings"
)

type claimsKey struct{}

// Middleware validates our own HS256 JWT tokens.
func Middleware(secret string) func(http.Handler) http.Handler {
	return MiddlewareWithCheck(secret, nil)
}

// MiddlewareWithCheck is Middleware plus a liveness check on every request: a valid signature
// alone must not keep a deleted user (or one whose role changed) logged in until the token expires.
// check returns false when the account behind the claims no longer exists or no longer matches.
func MiddlewareWithCheck(secret string, check func(ctx context.Context, c *Claims) (bool, error)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			rawToken := strings.TrimPrefix(authHeader, "Bearer ")
			claims, err := ParseToken(secret, rawToken)
			if err != nil {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
			if check != nil {
				ok, err := check(r.Context(), claims)
				if err != nil {
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				if !ok {
					http.Error(w, "invalid token", http.StatusUnauthorized)
					return
				}
			}
			ctx := context.WithValue(r.Context(), claimsKey{}, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ClaimsFromContext extracts JWT claims stored by Middleware.
func ClaimsFromContext(ctx context.Context) *Claims {
	c, _ := ctx.Value(claimsKey{}).(*Claims)
	return c
}

// RequireAdmin rejects requests from non-admin users with 403.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFromContext(r.Context())
		if claims == nil || claims.Role != "admin" {
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ContextWithClaims returns ctx carrying claims, as Middleware does after validating a token.
// Intended for tests of handlers and middleware that read ClaimsFromContext.
func ContextWithClaims(ctx context.Context, c *Claims) context.Context {
	return context.WithValue(ctx, claimsKey{}, c)
}
