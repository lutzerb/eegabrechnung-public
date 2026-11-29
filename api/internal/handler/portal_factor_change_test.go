package handler

import (
	"testing"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func TestPortalFactorChangeFor(t *testing.T) {
	now := time.Now()
	f := 50.0
	mk := func(status, errMsg string, age time.Duration) domain.EDAProcess {
		return domain.EDAProcess{Status: status, ErrorMsg: errMsg, InitiatedAt: now.Add(-age), ParticipationFactor: &f}
	}

	if fc := portalFactorChangeFor(mk("sent", "", time.Hour), now); fc == nil || fc.Status != "in_progress" {
		t.Fatalf("sent: got %+v", fc)
	}
	fc := portalFactorChangeFor(mk("rejected", "ABLEHNUNG_CPF response_codes=[188]", time.Hour), now)
	if fc == nil || fc.Status != "failed" || len(fc.Reasons) != 1 {
		t.Fatalf("rejected: got %+v", fc)
	}
	if fc := portalFactorChangeFor(mk("error", "send failed", time.Hour), now); fc == nil || fc.Status != "failed" || len(fc.Reasons) != 0 {
		t.Fatalf("error: got %+v", fc)
	}
	if fc := portalFactorChangeFor(mk("rejected", "", 31*24*time.Hour), now); fc != nil {
		t.Fatalf("old failure should be hidden, got %+v", fc)
	}
	if fc := portalFactorChangeFor(mk("completed", "", 8*24*time.Hour), now); fc != nil {
		t.Fatalf("old completion should be hidden, got %+v", fc)
	}
}
