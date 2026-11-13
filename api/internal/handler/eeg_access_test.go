package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/db"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// Needs a scratch PostgreSQL (migrations are applied): TEST_DATABASE_URL=postgres://…
func TestEEGAccessGuard(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	orgA, orgB := uuid.New(), uuid.New()
	eegA1, eegA2, eegB := uuid.New(), uuid.New(), uuid.New()
	admin, assigned, unassigned := uuid.New(), uuid.New(), uuid.New()
	for _, o := range []uuid.UUID{orgA, orgB} {
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug, portal_base_url) VALUES ($1, $2, $2, '')`, o, o.String()); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct{ id, org uuid.UUID }{{eegA1, orgA}, {eegA2, orgA}, {eegB, orgB}} {
		if _, err := pool.Exec(ctx, `INSERT INTO eegs (id, organization_id, gemeinschaft_id, netzbetreiber, name) VALUES ($1,$2,$3,'NB','x')`,
			e.id, e.org, e.id.String()); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []struct {
		id   uuid.UUID
		role string
	}{{admin, "admin"}, {assigned, "user"}, {unassigned, "user"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, organization_id, email, password_hash, name, role) VALUES ($1,$2,$3,'x','x',$4)`,
			u.id, orgA, u.id.String(), u.role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_eeg_assignments (user_id, eeg_id) VALUES ($1,$2)`, assigned, eegA1); err != nil {
		t.Fatal(err)
	}

	repo := repository.NewEEGRepository(pool, make([]byte, 32))
	h := EEGAccessGuard(repo)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))

	cases := []struct {
		name string
		user uuid.UUID
		role string
		eeg  uuid.UUID
		path string
		want int
	}{
		{"admin own EEG", admin, "admin", eegA1, "/members", 200},
		{"admin other EEG of org", admin, "admin", eegA2, "/export/stammdaten", 200},
		{"admin foreign org", admin, "admin", eegB, "/members", 404},
		{"assigned user", assigned, "user", eegA1, "/export/stammdaten", 200},
		{"assigned user, other EEG", assigned, "user", eegA2, "/export/stammdaten", 404},
		{"unassigned user", unassigned, "user", eegA1, "/export/stammdaten", 404},
		{"unassigned user, EEG itself", unassigned, "user", eegA1, "", 404},
		{"unassigned user, backup", unassigned, "user", eegA1, "/backup", 404},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/api/v1/eegs/"+c.eeg.String()+c.path, nil)
		cl := &auth.Claims{OrganizationID: orgA, Role: c.role}
		cl.Subject = c.user.String()
		req = req.WithContext(auth.ContextWithClaims(req.Context(), cl))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
		}
	}

	// Non-EEG paths and non-UUID segments pass through untouched.
	for _, p := range []string{"/api/v1/eegs", "/api/v1/eegs/not-a-uuid/members", "/api/v1/admin/users"} {
		req := httptest.NewRequest("GET", p, nil)
		req = req.WithContext(auth.ContextWithClaims(req.Context(), &auth.Claims{OrganizationID: orgA, Role: "user"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("%s: got %d, want 200", p, rec.Code)
		}
	}
}
