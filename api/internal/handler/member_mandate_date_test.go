package handler

import (
	"strings"
	"testing"
	"time"
)

func TestParseManualMandateDate(t *testing.T) {
	got, err := parseManualMandateDate("2025-05-01")
	if err != nil || got == nil {
		t.Fatalf("valid date: got %v, %v", got, err)
	}
	// Stored at 12:00 UTC so the calendar day is identical in UTC and Europe/Vienna.
	vienna, _ := time.LoadLocation("Europe/Vienna")
	if got.UTC().Format("2006-01-02") != "2025-05-01" || got.In(vienna).Format("2006-01-02") != "2025-05-01" {
		t.Errorf("date shifted: %v", got)
	}
	if mandateDateString(got) != "2025-05-01" {
		t.Errorf("mandateDateString round trip: %q", mandateDateString(got))
	}

	if got, err := parseManualMandateDate("  "); err != nil || got != nil {
		t.Errorf("empty: want nil,nil got %v,%v", got, err)
	}
	if _, err := parseManualMandateDate("01.05.2025"); err == nil {
		t.Error("wrong format must be rejected")
	}
	future := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	if _, err := parseManualMandateDate(future); err == nil {
		t.Error("future date must be rejected")
	}
	if mandateDateString(nil) != "" {
		t.Error("nil timestamp must render as empty string")
	}
}

func TestMemberRequestValidateExtraFields(t *testing.T) {
	long := strings.Repeat("x", maxKontoinhaberLen+1)
	ok := strings.Repeat("x", maxKontoinhaberLen)
	if msg := (&memberRequest{Kontoinhaber: &long}).validateExtraFields(); msg == "" {
		t.Error("too long Kontoinhaber must be rejected")
	}
	if msg := (&memberRequest{Kontoinhaber: &ok}).validateExtraFields(); msg != "" {
		t.Errorf("70 chars must pass: %s", msg)
	}
	if msg := (&memberRequest{}).validateExtraFields(); msg != "" {
		t.Errorf("omitted fields must pass: %s", msg)
	}
}
