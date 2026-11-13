package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/db"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// Restores manipulated backup files into one EEG of an organization and checks that a second EEG of
// the same organization stays untouched. Needs a scratch PostgreSQL: TEST_DATABASE_URL=postgres://…
func TestRestoreManipulatedBackup(t *testing.T) {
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

	org, target, victim := uuid.New(), uuid.New(), uuid.New()
	victimMember := uuid.New()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO organizations (id, name, slug, portal_base_url) VALUES ($1,$2,$2,'')`, org, org.String())
	for _, e := range []uuid.UUID{target, victim} {
		mustExec(`INSERT INTO eegs (id, organization_id, gemeinschaft_id, netzbetreiber, name) VALUES ($1,$2,$3,'NB','x')`, e, org, e.String())
	}
	mustExec(`INSERT INTO members (id, eeg_id, mitglieds_nr, name1, email) VALUES ($1,$2,'V1','Opfer','')`, victimMember, victim)

	repo := repository.NewEEGRepository(pool, make([]byte, 32))
	h := NewBackupHandler(pool, repo, nil, nil, nil, nil, nil, nil, nil)

	restore := func(role string, b EEGBackup) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(b)
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "backup.json")
		fw.Write(raw)
		mw.Close()
		req := httptest.NewRequest("POST", "/api/v1/eegs/"+target.String()+"/restore", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rc := chi.NewRouteContext()
		rc.URLParams.Add("eegID", target.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
		req = req.WithContext(auth.ContextWithClaims(req.Context(), &auth.Claims{OrganizationID: org, Role: role}))
		rec := httptest.NewRecorder()
		h.Restore(rec, req)
		return rec
	}
	base := func(included ...string) EEGBackup {
		return EEGBackup{Version: "1", CreatedAt: time.Now(), Included: included, EEG: domain.EEG{ID: target}}
	}

	t.Run("non-admin", func(t *testing.T) {
		if rec := restore("user", base("members")); rec.Code != http.StatusForbidden {
			t.Fatalf("status %d", rec.Code)
		}
	})

	t.Run("member ID of another EEG", func(t *testing.T) {
		b := base("members")
		b.Members = []domain.Member{{ID: victimMember, EegID: target, MitgliedsNr: "X", Name1: "Angreifer"}}
		rec := restore("admin", b)
		if rec.Code == http.StatusOK {
			t.Fatalf("restore accepted: %s", rec.Body)
		}
		var eeg uuid.UUID
		var name string
		if err := pool.QueryRow(ctx, `SELECT eeg_id, name1 FROM members WHERE id=$1`, victimMember).Scan(&eeg, &name); err != nil {
			t.Fatal(err)
		}
		if eeg != victim || name != "Opfer" {
			t.Fatalf("victim member changed: eeg=%s name=%s", eeg, name)
		}
	})

	t.Run("foreign eeg_id in rows", func(t *testing.T) {
		b := base("members")
		b.Members = []domain.Member{{ID: uuid.New(), EegID: victim, MitgliedsNr: "Y", Name1: "Fremd"}}
		if rec := restore("admin", b); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
	})

	t.Run("invoice pdf path outside invoice dir", func(t *testing.T) {
		mid, iid := uuid.New(), uuid.New()
		b := base("members", "invoices")
		b.Members = []domain.Member{{ID: mid, EegID: target, MitgliedsNr: "Z", Name1: "Neu"}}
		b.Invoices = []domain.Invoice{{ID: iid, MemberID: mid, EegID: target,
			PeriodStart: time.Now(), PeriodEnd: time.Now(), Status: "draft",
			PdfPath: "/proc/self/environ", StornoPdfPath: "../../etc/passwd"}}
		rec := restore("admin", b)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		var p, sp string
		if err := pool.QueryRow(ctx, `SELECT coalesce(pdf_path,''), coalesce(storno_pdf_path,'') FROM invoices WHERE id=$1`, iid).Scan(&p, &sp); err != nil {
			t.Fatal(err)
		}
		if p != "" || sp != "" {
			t.Fatalf("paths kept: %q %q", p, sp)
		}
	})
}
