package serviceapi

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/billing"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func TestProblemFromRunError(t *testing.T) {
	d := &Deps{}
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"overlap", &billing.OverlapError{Existing: &domain.BillingRun{ID: uuid.New(), PeriodStart: time.Now(), PeriodEnd: time.Now()}}, http.StatusConflict, CodeOverlap},
		{"gaps", &billing.DataGapError{Details: []repository.MeterPointGapDetail{{Zaehlpunkt: zp1, MissingDays: []string{"2026-01-01"}}}}, http.StatusUnprocessableEntity, CodeDataGaps},
		{"no readings", billing.ErrNoReadings, http.StatusUnprocessableEntity, CodeNoReadings},
		{"internal hides details", errors.New("pq: connection refused to 10.0.0.5"), http.StatusInternalServerError, CodeInternal},
	}
	for _, c := range cases {
		p := d.problemFromRunError(c.err)
		if p.Status != c.status || p.Code != c.code {
			t.Errorf("%s: %d %s", c.name, p.Status, p.Code)
		}
		if c.code == CodeInternal && p.Detail != "" && (len(p.Detail) == 0 || containsAny(p.Detail, "pq:", "10.0.0.5")) {
			t.Errorf("internal error leaks details: %q", p.Detail)
		}
	}
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		for i := 0; i+len(x) <= len(s); i++ {
			if s[i:i+len(x)] == x {
				return true
			}
		}
	}
	return false
}
