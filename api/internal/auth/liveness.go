package auth

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// AccountLookup returns the current organization and role of a user; ok=false if the user is gone.
type AccountLookup func(ctx context.Context, userID uuid.UUID) (orgID uuid.UUID, role string, ok bool, err error)

// NewLivenessCheck builds the check for MiddlewareWithCheck. Results are cached for ttl so the
// users table is not queried on every request; a deleted user or a changed role/organization
// therefore loses access within ttl instead of at token expiry (8 h).
func NewLivenessCheck(lookup AccountLookup, ttl time.Duration) func(ctx context.Context, c *Claims) (bool, error) {
	type entry struct {
		ok      bool
		expires time.Time
	}
	var mu sync.Mutex
	cache := map[string]entry{}

	return func(ctx context.Context, c *Claims) (bool, error) {
		uid, err := uuid.Parse(c.Subject)
		if err != nil {
			return false, nil
		}
		key := c.Subject + "|" + c.OrganizationID.String() + "|" + c.Role
		now := time.Now()

		mu.Lock()
		if e, hit := cache[key]; hit && now.Before(e.expires) {
			mu.Unlock()
			return e.ok, nil
		}
		mu.Unlock()

		org, role, ok, err := lookup(ctx, uid)
		if err != nil {
			return false, err
		}
		ok = ok && org == c.OrganizationID && role == c.Role

		mu.Lock()
		if len(cache) > 10000 {
			cache = map[string]entry{}
		}
		cache[key] = entry{ok: ok, expires: now.Add(ttl)}
		mu.Unlock()
		return ok, nil
	}
}
