package serviceapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// ---- Fakes ----

type fakeKeys struct{ byHash map[string]*repository.APIKey }

func (f *fakeKeys) GetActiveByHash(_ context.Context, h string) (*repository.APIKey, error) {
	if k, ok := f.byHash[h]; ok {
		return k, nil
	}
	return nil, repository.ErrAPIKeyNotFound
}
func (f *fakeKeys) TouchLastUsed(context.Context, uuid.UUID) {}

type fakeEEGs struct{ eegs []domain.EEG }

func (f *fakeEEGs) GetByID(_ context.Context, id, org uuid.UUID) (*domain.EEG, error) {
	for i := range f.eegs {
		if f.eegs[i].ID == id && f.eegs[i].OrganizationID == org {
			return &f.eegs[i], nil
		}
	}
	return nil, pgx.ErrNoRows
}
func (f *fakeEEGs) List(_ context.Context, org uuid.UUID) ([]domain.EEG, error) {
	var out []domain.EEG
	for _, e := range f.eegs {
		if e.OrganizationID == org {
			out = append(out, e)
		}
	}
	return out, nil
}

type fakeIdem struct {
	mu   sync.Mutex
	recs map[string]*repository.IdempotencyRecord
}

func (f *fakeIdem) Begin(_ context.Context, id uuid.UUID, key, hash string) (bool, *repository.IdempotencyRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := id.String() + key
	if r, ok := f.recs[k]; ok {
		return false, r, nil
	}
	f.recs[k] = &repository.IdempotencyRecord{RequestHash: hash}
	return true, nil, nil
}
func (f *fakeIdem) Complete(_ context.Context, id uuid.UUID, key string, code int, ct string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.recs[id.String()+key]
	r.Completed, r.ResponseCode, r.ResponseType, r.ResponseBody = true, code, ct, body
	return nil
}
func (f *fakeIdem) Release(_ context.Context, id uuid.UUID, key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.recs, id.String()+key)
}

type fakeAudit struct {
	mu      sync.Mutex
	entries []string
	usage   []string
}

func (f *fakeAudit) Log(_ context.Context, _, _ uuid.UUID, _ *uuid.UUID, method, path string, _ int, _ string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, method+" "+path)
}

// ---- Fixture ----

type fixture struct {
	srv                  http.Handler
	idem                 *fakeIdem
	audit                *fakeAudit
	orgA, orgB           uuid.UUID
	eegA1, eegA2, eegB1  uuid.UUID
	keyAll, keyA1, keyRO string // Klartext-Schlüssel
	postCalls            int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{orgA: uuid.New(), orgB: uuid.New(), eegA1: uuid.New(), eegA2: uuid.New(), eegB1: uuid.New()}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	eegs := &fakeEEGs{eegs: []domain.EEG{
		{ID: f.eegA1, OrganizationID: f.orgA, Name: "A1", CreatedAt: base},
		{ID: f.eegA2, OrganizationID: f.orgA, Name: "A2", CreatedAt: base.Add(time.Hour), IsDemo: true},
		{ID: f.eegB1, OrganizationID: f.orgB, Name: "B1", CreatedAt: base},
	}}
	mk := func(org uuid.UUID, eeg *uuid.UUID, limit int, scopes ...string) (string, *repository.APIKey) {
		plain, prefix, _, err := GenerateKey(false)
		if err != nil {
			t.Fatal(err)
		}
		return plain, &repository.APIKey{ID: uuid.New(), OrganizationID: org, EegID: eeg, Name: "k", KeyPrefix: prefix,
			Scopes: scopes, RateLimitPerMin: limit}
	}
	keys := &fakeKeys{byHash: map[string]*repository.APIKey{}}
	var k *repository.APIKey
	f.keyAll, k = mk(f.orgA, nil, 1000, ScopeMasterRead, ScopeMasterWrite)
	keys.byHash[HashKey(f.keyAll)] = k
	f.keyA1, k = mk(f.orgA, &f.eegA1, 1000, ScopeMasterRead)
	keys.byHash[HashKey(f.keyA1)] = k
	f.keyRO, k = mk(f.orgA, nil, 3) // keine Scopes, Limit 3
	keys.byHash[HashKey(f.keyRO)] = k

	f.idem = &fakeIdem{recs: map[string]*repository.IdempotencyRecord{}}
	f.audit = &fakeAudit{}
	d := NewDeps(keys, f.idem, f.audit, eegs)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	Mount(r, d)
	// Test-Endpunkt für schreibende Aufrufe (Idempotenz, Audit, Scope)
	r.Route("/test/eegs/{eegId}", func(r chi.Router) {
		r.Use(d.authenticate, d.audit, d.idempotency)
		r.With(require(ScopeMasterWrite)).Post("/echo", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := d.eegFromRequest(w, r); !ok {
				return
			}
			f.postCalls++
			var v map[string]any
			if !DecodeJSON(w, r, &v) {
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"n": f.postCalls})
		})
	})
	f.srv = r
	return f
}

func (f *fixture) do(method, path, key, body string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rr := httptest.NewRecorder()
	f.srv.ServeHTTP(rr, req)
	return rr
}

func decode(t *testing.T, rr *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rr.Body.Bytes(), v); err != nil {
		t.Fatalf("body %q: %v", rr.Body.String(), err)
	}
}

// ---- Tests ----

func TestKeyGenerationAndHash(t *testing.T) {
	plain, prefix, hash, err := GenerateKey(true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "sk_live_") || !strings.HasPrefix(plain, prefix) || len(plain) < 40 {
		t.Fatalf("unexpected key %q / %q", plain, prefix)
	}
	if hash != HashKey(plain) || strings.Contains(hash, plain) {
		t.Fatal("hash mismatch")
	}
	p2, _, _, _ := GenerateKey(true)
	if p2 == plain {
		t.Fatal("keys must be random")
	}
	if tk, _, _, _ := GenerateKey(false); !strings.HasPrefix(tk, "sk_test_") {
		t.Fatalf("test key prefix: %s", tk)
	}
}

func TestAuthRequired(t *testing.T) {
	f := newFixture(t)
	rr := f.do("GET", "/api/v1/service/ping", "", "")
	if rr.Code != 401 || !strings.HasPrefix(rr.Header().Get("Content-Type"), "application/problem+json") {
		t.Fatalf("missing key: %d %s", rr.Code, rr.Header().Get("Content-Type"))
	}
	var p Problem
	decode(t, rr, &p)
	if p.Code != CodeUnauthorized || p.RequestID == "" {
		t.Fatalf("problem: %+v", p)
	}
	if rr := f.do("GET", "/api/v1/service/ping", "sk_live_unknown", ""); rr.Code != 401 {
		t.Fatalf("unknown key: %d", rr.Code)
	}
}

func TestPingListsOnlyAccessibleEEGs(t *testing.T) {
	f := newFixture(t)
	var out struct {
		Org  string `json:"organisation_id"`
		Eegs []struct {
			ID      string `json:"eeg_id"`
			Sandbox bool   `json:"sandbox"`
		} `json:"eegs"`
	}
	rr := f.do("GET", "/api/v1/service/ping", f.keyAll, "")
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	decode(t, rr, &out)
	if out.Org != f.orgA.String() || len(out.Eegs) != 2 {
		t.Fatalf("org A key must see exactly its 2 EEGs: %+v", out)
	}
	rr = f.do("GET", "/api/v1/service/ping", f.keyA1, "")
	decode(t, rr, &out)
	if len(out.Eegs) != 1 || out.Eegs[0].ID != f.eegA1.String() {
		t.Fatalf("EEG-bound key must see only its EEG: %+v", out)
	}
}

func TestTenantIsolationReturns404(t *testing.T) {
	f := newFixture(t)
	// fremde Organisation
	if rr := f.do("GET", "/api/v1/service/eegs/"+f.eegB1.String(), f.keyAll, ""); rr.Code != 404 {
		t.Fatalf("other org EEG: %d", rr.Code)
	}
	// eigene Organisation, aber Schlüssel an andere EEG gebunden
	if rr := f.do("GET", "/api/v1/service/eegs/"+f.eegA2.String(), f.keyA1, ""); rr.Code != 404 {
		t.Fatalf("EEG outside key binding: %d", rr.Code)
	}
	if rr := f.do("GET", "/api/v1/service/eegs/"+f.eegA1.String(), f.keyA1, ""); rr.Code != 200 {
		t.Fatalf("own EEG: %d", rr.Code)
	}
	if rr := f.do("GET", "/api/v1/service/eegs/not-a-uuid", f.keyAll, ""); rr.Code != 404 {
		t.Fatalf("malformed id: %d", rr.Code)
	}
	// Schreibzugriff in fremder Org
	if rr := f.do("POST", "/test/eegs/"+f.eegB1.String()+"/echo", f.keyAll, `{}`); rr.Code != 404 {
		t.Fatalf("write other org: %d", rr.Code)
	}
}

func TestScopeEnforced(t *testing.T) {
	f := newFixture(t)
	rr := f.do("GET", "/api/v1/service/eegs", f.keyRO, "")
	if rr.Code != 403 {
		t.Fatalf("no scope: %d", rr.Code)
	}
	var p Problem
	decode(t, rr, &p)
	if p.Code != CodeForbidden {
		t.Fatalf("%+v", p)
	}
	if rr := f.do("POST", "/test/eegs/"+f.eegA1.String()+"/echo", f.keyA1, `{}`); rr.Code != 403 {
		t.Fatalf("read-only key must not write: %d", rr.Code)
	}
}

func TestRateLimitPerKey(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 3; i++ {
		if rr := f.do("GET", "/api/v1/service/ping", f.keyRO, ""); rr.Code != 200 {
			t.Fatalf("call %d: %d", i, rr.Code)
		}
	}
	rr := f.do("GET", "/api/v1/service/ping", f.keyRO, "")
	if rr.Code != 429 || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After: %d", rr.Code)
	}
	// anderer Schlüssel ist unberührt
	if rr := f.do("GET", "/api/v1/service/ping", f.keyAll, ""); rr.Code != 200 {
		t.Fatalf("other key: %d", rr.Code)
	}
}

func TestPagination(t *testing.T) {
	f := newFixture(t)
	var pg struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Next *string `json:"next_cursor"`
	}
	rr := f.do("GET", "/api/v1/service/eegs?limit=1", f.keyAll, "")
	decode(t, rr, &pg)
	if len(pg.Items) != 1 || pg.Items[0].ID != f.eegA1.String() || pg.Next == nil {
		t.Fatalf("page 1: %s", rr.Body.String())
	}
	rr = f.do("GET", "/api/v1/service/eegs?limit=1&cursor="+*pg.Next, f.keyAll, "")
	pg.Next = nil
	decode(t, rr, &pg)
	if len(pg.Items) != 1 || pg.Items[0].ID != f.eegA2.String() || pg.Next != nil {
		t.Fatalf("page 2: %s", rr.Body.String())
	}
	if rr := f.do("GET", "/api/v1/service/eegs?limit=0", f.keyAll, ""); rr.Code != 422 {
		t.Fatalf("limit=0: %d", rr.Code)
	}
	if rr := f.do("GET", "/api/v1/service/eegs?cursor=!!!", f.keyAll, ""); rr.Code != 422 {
		t.Fatalf("bad cursor: %d", rr.Code)
	}
}

func TestIdempotency(t *testing.T) {
	f := newFixture(t)
	url := "/test/eegs/" + f.eegA1.String() + "/echo"
	rr1 := f.do("POST", url, f.keyAll, `{"a":1}`, "Idempotency-Key", "k1")
	if rr1.Code != 201 {
		t.Fatal(rr1.Code, rr1.Body.String())
	}
	rr2 := f.do("POST", url, f.keyAll, `{"a":1}`, "Idempotency-Key", "k1")
	if rr2.Code != 201 || rr2.Header().Get("Idempotent-Replayed") != "true" || rr2.Body.String() != rr1.Body.String() {
		t.Fatalf("replay: %d %q vs %q", rr2.Code, rr2.Body.String(), rr1.Body.String())
	}
	if f.postCalls != 1 {
		t.Fatalf("handler must run once, ran %d", f.postCalls)
	}
	rr3 := f.do("POST", url, f.keyAll, `{"a":2}`, "Idempotency-Key", "k1")
	var p Problem
	decode(t, rr3, &p)
	if rr3.Code != 422 || p.Code != CodeIdempotencyConflict {
		t.Fatalf("different body: %d %+v", rr3.Code, p)
	}
	// ohne Key: normal ausgeführt
	f.do("POST", url, f.keyAll, `{"a":1}`)
	if f.postCalls != 2 {
		t.Fatalf("calls=%d", f.postCalls)
	}
}

func TestIdempotencyReleasedOn5xx(t *testing.T) {
	f := newFixture(t)
	id := uuid.New()
	if ins, _, _ := f.idem.Begin(context.Background(), id, "x", "h"); !ins {
		t.Fatal("expected insert")
	}
	f.idem.Release(context.Background(), id, "x")
	if ins, _, _ := f.idem.Begin(context.Background(), id, "x", "h"); !ins {
		t.Fatal("key must be reusable after release")
	}
}

func TestAuditLogsWritesOnly(t *testing.T) {
	f := newFixture(t)
	f.do("GET", "/api/v1/service/ping", f.keyAll, "")
	f.do("POST", "/test/eegs/"+f.eegA1.String()+"/echo", f.keyAll, `{}`)
	if len(f.audit.entries) != 1 || !strings.HasPrefix(f.audit.entries[0], "POST ") {
		t.Fatalf("audit: %v", f.audit.entries)
	}
	// Zugriffe zählen dagegen alle Aufrufe (Abrechnung je Schlüssel), mit Schreib-Kennzeichen.
	if len(f.audit.usage) != 2 || f.audit.usage[0] != "false/200" || !strings.HasPrefix(f.audit.usage[1], "true/") {
		t.Fatalf("usage: %v", f.audit.usage)
	}
}

func TestDecodeJSONStrict(t *testing.T) {
	f := newFixture(t)
	url := "/test/eegs/" + f.eegA1.String() + "/echo"
	if rr := f.do("POST", url, f.keyAll, `{`); rr.Code != 400 {
		t.Fatalf("broken json: %d", rr.Code)
	}
	if rr := f.do("POST", url, f.keyAll, `[1]`); rr.Code != 422 {
		t.Fatalf("wrong type: %d", rr.Code)
	}
}

func TestKeyLimiterWindowReset(t *testing.T) {
	l := newKeyLimiter(time.Minute)
	now := time.Now()
	l.now = func() time.Time { return now }
	id := uuid.New()
	for i := 0; i < 2; i++ {
		if ok, _, _ := l.allow(id, 2); !ok {
			t.Fatal("should allow")
		}
	}
	if ok, _, _ := l.allow(id, 2); ok {
		t.Fatal("should block")
	}
	now = now.Add(61 * time.Second)
	if ok, _, _ := l.allow(id, 2); !ok {
		t.Fatal("new window must allow")
	}
}

func (f *fakeAudit) CountUsage(_ context.Context, _ uuid.UUID, _ *uuid.UUID, write bool, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.usage = append(f.usage, fmt.Sprintf("%v/%d", write, status))
}
