package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLimitBody(t *testing.T) {
	h := LimitBody(10)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}
	}))
	do := func(ct, body string) int {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := do("application/json", "0123456789"); c != 200 {
		t.Errorf("at limit: %d", c)
	}
	if c := do("application/json", "0123456789x"); c != 413 {
		t.Errorf("over limit: %d", c)
	}
	if c := do("multipart/form-data; boundary=x", strings.Repeat("a", 100)); c != 200 {
		t.Errorf("multipart is capped per handler, got %d", c)
	}
}
