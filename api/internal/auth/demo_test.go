package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestDemoGuard(t *testing.T) {
	eeg := "00000000-0000-0000-0000-000000000010"
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := DemoGuard(ok)

	cases := []struct {
		org    uuid.UUID
		method string
		path   string
		want   int
	}{
		{DemoOrganizationID, "GET", "/api/v1/eegs/" + eeg + "/members", 200},
		{DemoOrganizationID, "GET", "/api/v1/eegs/" + eeg + "/backup", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/members", 200},
		{DemoOrganizationID, "DELETE", "/api/v1/eegs/" + eeg + "/members/x/meter-points/y", 200},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/billing/run", 200},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/restore", 403},
		{DemoOrganizationID, "PUT", "/api/v1/eegs/" + eeg, 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs", 403},
		{DemoOrganizationID, "DELETE", "/api/v1/eegs/" + eeg, 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/logo", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/import/energiedaten", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/communications", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/ea/belege", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/portal-extensions", 403},
		{DemoOrganizationID, "POST", "/api/v1/admin/users", 403},
		{DemoOrganizationID, "POST", "/api/v1/app-backends", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/members/../restore", 403},
		{DemoOrganizationID, "POST", "/api/v1/eegs/" + eeg + "/members/%2e%2e/restore", 403},
		{DemoOrganizationID, "POST", "/x/api/v1/eegs/" + eeg + "/members", 403},
		{uuid.New(), "POST", "/api/v1/eegs/" + eeg + "/restore", 200},
		{uuid.New(), "GET", "/api/v1/eegs/" + eeg + "/backup", 200},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		req = req.WithContext(context.WithValue(req.Context(), claimsKey{}, &Claims{OrganizationID: c.org, Role: "admin"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s (org=%s): got %d, want %d", c.method, c.path, c.org, rec.Code, c.want)
		}
	}
}
