package eda

import (
	"strings"
	"testing"
	"time"

	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
)

func TestResponseCodesFromErrMsg(t *testing.T) {
	cases := map[string][]string{
		"ABBRUCH_ECON response_codes=[203]":      {"203"},
		"ABLEHNUNG_ECON response_codes=[86 188]": {"86", "188"},
		"ABLEHNUNG_CPF response_codes=[]":        nil,
		"Zustimmung durch Kunden widerrufen":     nil,
	}
	for in, want := range cases {
		got := ResponseCodesFromErrMsg(in)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("ResponseCodesFromErrMsg(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestDescribeResponseCodes(t *testing.T) {
	got := DescribeResponseCodes([]string{"203", "189", "9999", ""})
	want := "203 – Zustimmung wurde entzogen; 189 – Zählpunkt ist der Gemeinschafts-ID nicht zugeordnet; 9999 – (unbekannter Code)"
	if got != want {
		t.Errorf("DescribeResponseCodes = %q, want %q", got, want)
	}
	if DescribeResponseCodes(nil) != "" {
		t.Error("DescribeResponseCodes(nil) should be empty")
	}
}

func TestEffectiveRevokeEnd(t *testing.T) {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }

	// Wiener Netze: ConsentEnd 30.09. for a participation that started 01.10. → close on 01.10.
	start := day(10, 1)
	if got := effectiveRevokeEnd(day(9, 30), &start); !got.Equal(day(10, 1)) {
		t.Errorf("end before start: got %v, want 01.10.", got)
	}
	// Normal case: end after start stays as sent.
	if got := effectiveRevokeEnd(day(10, 20), &start); !got.Equal(day(10, 20)) {
		t.Errorf("end after start: got %v, want 20.10.", got)
	}
	// No registriert_seit: use ConsentEnd unchanged.
	if got := effectiveRevokeEnd(day(9, 30), nil); !got.Equal(day(9, 30)) {
		t.Errorf("no start: got %v, want 30.09.", got)
	}
}

func TestRevokeAdvice(t *testing.T) {
	granularity := &edaxml.CMRevokeDoc{MessageCode: "AUFHEBUNG_CCMI", ReasonKey: 2}
	if a := revokeAdvice(granularity, true); !strings.Contains(a, "Viertelstundenmessung") {
		t.Errorf("ReasonKey 2 advice should point to the quarter-hour measurement, got %q", a)
	}
	customer := &edaxml.CMRevokeDoc{MessageCode: "AUFHEBUNG_CCMS"}
	if a := revokeAdvice(customer, false); !strings.Contains(a, "zurückgezogen") {
		t.Errorf("customer revoke advice unexpected: %q", a)
	}
}
