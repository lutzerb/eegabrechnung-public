package serviceapi

import (
	"strings"
	"testing"
)

const (
	zp1 = "AT0010000000000000000000000000001"
	zp2 = "AT0010000000000000000000000000002"
)

func errFields(errs []FieldError) string {
	var f []string
	for _, e := range errs {
		f = append(f, e.Field)
	}
	return strings.Join(f, ",")
}

func TestValidateMemberOK(t *testing.T) {
	p, errs := validateMember(MemberUpsert{
		ExternalID: " ext-1 ", Name1: "  Anna\r\n Muster ", Email: "a@example.com", IBAN: "at61 1904 3002 3457 3201",
		BeitrittDatum: "2026-01-01", AustrittDatum: "2026-12-31",
		Zaehlpunkte: []MeterPointUpsert{
			{Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", RegistriertSeit: "2026-01-01"},
			{Zaehlpunkt: zp2, Energierichtung: "GENERATION", Erzeugungsart: strPtr("PV"), RegistriertSeit: "2026-01-01", AbgemeldetAm: strPtr("2026-06-30")},
		},
	}, "")
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if p.ExternalID != "ext-1" || strings.ContainsAny(p.Name1, "\r\n") || p.IBAN != "AT611904300234573201" {
		t.Fatalf("normalization failed: %+v", p)
	}
	if p.mpDates[1].abgemeldet == nil || p.mpDates[0].registriert.IsZero() {
		t.Fatal("dates not parsed")
	}
}

func TestValidateMemberErrors(t *testing.T) {
	cases := []struct {
		name string
		in   MemberUpsert
		want string
	}{
		{"missing ids", MemberUpsert{}, "external_id,name1"},
		{"bad iban", MemberUpsert{ExternalID: "a", Name1: "x", IBAN: "AT62 1904 3002 3457 3201"}, "iban"},
		{"bad email", MemberUpsert{ExternalID: "a", Name1: "x", Email: "nope"}, "email"},
		{"bad role+status", MemberUpsert{ExternalID: "a", Name1: "x", BusinessRole: "boss", Status: "NEW"}, "business_role,status"},
		{"austritt before beitritt", MemberUpsert{ExternalID: "a", Name1: "x", BeitrittDatum: "2026-05-01", AustrittDatum: "2026-04-01"}, "austritt_datum"},
		{"bad date", MemberUpsert{ExternalID: "a", Name1: "x", BeitrittDatum: "01.05.2026"}, "beitritt_datum"},
		{"mandate without date", MemberUpsert{ExternalID: "a", Name1: "x", SepaMandat: &MandateProof{IP: "1.2.3.4"}}, "sepa_mandat.unterschrieben_am"},
		{"zaehlpunkt format", MemberUpsert{ExternalID: "a", Name1: "x", Zaehlpunkte: []MeterPointUpsert{{Zaehlpunkt: "AT123", Energierichtung: "CONSUMPTION", RegistriertSeit: "2026-01-01"}}}, "zaehlpunkte[0].zaehlpunkt"},
		{"zaehlpunkt duplicate", MemberUpsert{ExternalID: "a", Name1: "x", Zaehlpunkte: []MeterPointUpsert{
			{Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", RegistriertSeit: "2026-01-01"},
			{Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", RegistriertSeit: "2026-01-01"}}}, "zaehlpunkte[1].zaehlpunkt"},
		{"registriert_seit required", MemberUpsert{ExternalID: "a", Name1: "x", Zaehlpunkte: []MeterPointUpsert{{Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION"}}}, "zaehlpunkte[0].registriert_seit"},
		{"erzeugungsart only for generation", MemberUpsert{ExternalID: "a", Name1: "x", Zaehlpunkte: []MeterPointUpsert{{Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", Erzeugungsart: strPtr("PV"), RegistriertSeit: "2026-01-01"}}}, "zaehlpunkte[0].erzeugungsart"},
		{"abgemeldet before registriert", MemberUpsert{ExternalID: "a", Name1: "x", Zaehlpunkte: []MeterPointUpsert{{Zaehlpunkt: zp1, Energierichtung: "GENERATION", RegistriertSeit: "2026-03-01", AbgemeldetAm: strPtr("2026-02-01")}}}, "zaehlpunkte[0].abgemeldet_am"},
		{"bad direction", MemberUpsert{ExternalID: "a", Name1: "x", Zaehlpunkte: []MeterPointUpsert{{Zaehlpunkt: zp1, Energierichtung: "BOTH", RegistriertSeit: "2026-01-01"}}}, "zaehlpunkte[0].energierichtung"},
	}
	for _, c := range cases {
		_, errs := validateMember(c.in, "")
		if got := errFields(errs); got != c.want {
			t.Errorf("%s: fields %q, want %q (%v)", c.name, got, c.want, errs)
		}
	}
}

func TestValidateMemberBulkPrefix(t *testing.T) {
	_, errs := validateMember(MemberUpsert{ExternalID: "a"}, "members[3].")
	if len(errs) != 1 || errs[0].Field != "members[3].name1" {
		t.Fatalf("%v", errs)
	}
}

func TestMemberTypeDerivation(t *testing.T) {
	// memberType arbeitet auf domain.MeterPoint; hier nur die Kernfälle über die Richtungen
	if got := memberType(nil); got != "CONSUMER" {
		t.Fatalf("no ZP: %s", got)
	}
}

func TestChecksumStable(t *testing.T) {
	a := checksum([]string{"b", "a", "c"})
	b := checksum([]string{"c", "a", "b"})
	if a != b || a == checksum([]string{"a", "b"}) {
		t.Fatal("checksum must be order-independent and content-sensitive")
	}
}

func strPtr(s string) *string { return &s }
