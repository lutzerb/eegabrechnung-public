package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMiddlewareWithCheckRevokesDeletedUser(t *testing.T) {
	const secret = "s"
	uid, org := uuid.New(), uuid.New()
	exists, role := true, "admin"
	lookups := 0
	check := NewLivenessCheck(func(ctx context.Context, id uuid.UUID) (uuid.UUID, string, bool, error) {
		lookups++
		return org, role, exists, nil
	}, 20*time.Millisecond)

	h := MiddlewareWithCheck(secret, check)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	tok, _ := SignToken(secret, uid, org, "admin", time.Hour)
	call := func() int {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if c := call(); c != 200 {
		t.Fatalf("valid user: %d", c)
	}
	call()
	if lookups != 1 {
		t.Errorf("expected cached lookup, got %d lookups", lookups)
	}

	exists = false
	time.Sleep(30 * time.Millisecond)
	if c := call(); c != 401 {
		t.Errorf("deleted user still accepted: %d", c)
	}

	exists, role = true, "user"
	time.Sleep(30 * time.Millisecond)
	if c := call(); c != 401 {
		t.Errorf("role downgrade not enforced: %d", c)
	}
}
