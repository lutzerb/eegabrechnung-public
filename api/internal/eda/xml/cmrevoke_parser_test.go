package xml_test

import (
	"testing"
	"time"

	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
)

// wnCMRevokeCCMI is shaped like the AUFHEBUNG_CCMI Wiener Netze (AT001000) sent on 2026-10-02
// (ReasonKey 2, ConsentEnd as xs:date with time-zone suffix). Zählpunkt and IDs are dummies.
const wnCMRevokeCCMI = `<?xml version="1.0" encoding="UTF-8"?>
<ns:CMRevoke xmlns:ns="http://www.ebutilities.at/schemata/customerconsent/cmrevoke/01p10" xmlns:ct="http://www.ebutilities.at/schemata/customerprocesses/common/types/01p20">
  <ns:MarketParticipantDirectory DocumentMode="PROD" Duplicate="false" SchemaVersion="01.10">
    <ct:RoutingHeader>
      <ct:Sender AddressType="ECNumber"><ct:MessageAddress>AT001000</ct:MessageAddress></ct:Sender>
      <ct:Receiver AddressType="ECNumber"><ct:MessageAddress>RC100000</ct:MessageAddress></ct:Receiver>
      <ct:DocumentCreationDateTime>2026-10-02T07:50:05.898+02:00</ct:DocumentCreationDateTime>
    </ct:RoutingHeader>
    <ct:Sector>01</ct:Sector>
    <ns:MessageCode>AUFHEBUNG_CCMI</ns:MessageCode>
  </ns:MarketParticipantDirectory>
  <ns:ProcessDirectory>
    <ct:MessageId>AT001000MSGDUMMY</ct:MessageId>
    <ct:ConversationId>AT001000CONVDUMMY</ct:ConversationId>
    <ns:ConsentId>AT001000CONSENTDUMMY</ns:ConsentId>
    <ns:MeteringPoint>AT001000000000000000000000TESTZP01</ns:MeteringPoint>
    <ns:ConsentEnd>2026-09-30+02:00</ns:ConsentEnd>
    <ns:ReasonKey>2</ns:ReasonKey>
    <ns:Reason>Geforderte Granularität ist nicht mehr verfügbar</ns:Reason>
  </ns:ProcessDirectory>
</ns:CMRevoke>`

func TestParseCMRevoke_WienerNetzeConsentEndWithOffset(t *testing.T) {
	doc, err := edaxml.ParseCMRevoke(wnCMRevokeCCMI)
	if err != nil {
		t.Fatalf("ParseCMRevoke: %v", err)
	}
	if doc.MessageCode != "AUFHEBUNG_CCMI" || doc.ReasonKey != 2 || doc.To != "RC100000" {
		t.Fatalf("unexpected header fields: %+v", doc)
	}
	got, ok := doc.ConsentEndDate()
	if !ok {
		t.Fatalf("ConsentEndDate() not ok for %q — this is the bug that skipped abgemeldet_am and the operator mail", doc.ConsentEnd)
	}
	want := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("ConsentEndDate() = %v, want %v (calendar day, not shifted to 29.09.)", got, want)
	}
	if doc.ReasonText() != "Geforderte Granularität ist nicht mehr verfügbar" {
		t.Errorf("ReasonText() = %q", doc.ReasonText())
	}
}

func TestCMRevokeConsentEndDate_Variants(t *testing.T) {
	cases := []struct {
		in     string
		want   time.Time
		wantOK bool
	}{
		{"2026-09-30", time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC), true},
		{"2026-09-30+02:00", time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC), true},
		{"2026-12-31+01:00", time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), true},
		{" 2026-10-04+02:00 ", time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC), true},
		{"", time.Time{}, false},
		{"30.09.2026", time.Time{}, false},
	}
	for _, c := range cases {
		d := &edaxml.CMRevokeDoc{ConsentEnd: c.in}
		got, ok := d.ConsentEndDate()
		if ok != c.wantOK || (ok && !got.Equal(c.want)) {
			t.Errorf("ConsentEndDate(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.wantOK)
		}
	}
}
