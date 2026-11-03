package xml_test

import (
	"strings"
	"testing"
	"time"

	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
)

// From the 2026-10-05 cutover (CM_REV_SP_01.30) edanet rejects ProcessDate and
// expects ConsentId directly after ConversationId.
func TestBuildCMRevoke_NoProcessDateAfterCutover(t *testing.T) {
	out, err := edaxml.BuildCMRevoke(edaxml.CMRevokeParams{
		From: "RC105970", To: "AT002000",
		MessageID: "883f588d-4e6c-41da-ba3a-00e9fa9d2b89", ConversationID: "0091eec7-0f0b-4d92-aee0-cf153d021ba3",
		MeteringPoint: "AT0020000000000000000000020073736", ConsentID: "AT00200020260413120133576ff6241754f",
		ConsentEnd: time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "ProcessDate") {
		t.Fatalf("ProcessDate must not be emitted:\n%s", out)
	}
	order := []string{"ct:ConversationId", "cp:ConsentId", "cp:MeteringPoint", "cp:ConsentEnd"}
	last := -1
	for _, el := range order {
		i := strings.Index(out, "<"+el+">")
		if i <= last {
			t.Fatalf("element %s missing or out of order:\n%s", el, out)
		}
		last = i
	}
}
