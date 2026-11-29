package sepa

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func testEEG() *domain.EEG {
	return &domain.EEG{Name: "Test-EEG", IBAN: "AT611904300234573201", SepaCreditorID: "AT12ZZZ00000000001"}
}

func testMember(kontoinhaber string) *domain.Member {
	return &domain.Member{
		ID: uuid.New(), MitgliedsNr: "0001", Name1: "Maria", Name2: "Muster",
		IBAN: "AT483200000012345864", Kontoinhaber: kontoinhaber, CreatedAt: time.Now(),
	}
}

func TestPain008DebtorName_UsesKontoinhaber(t *testing.T) {
	for _, tc := range []struct{ kontoinhaber, want string }{
		{"", "<Nm>Maria Muster</Nm>"},
		{"Muster GmbH", "<Nm>Muster GmbH</Nm>"},
	} {
		inv := &domain.Invoice{ID: uuid.New(), TotalAmount: 12.34, PeriodStart: time.Now(), CreatedAt: time.Now()}
		out, err := GeneratePain008(testEEG(), []Pain008Entry{{Invoice: inv, Member: testMember(tc.kontoinhaber)}})
		if err != nil {
			t.Fatalf("GeneratePain008: %v", err)
		}
		s := string(out)
		dbtr := s[strings.Index(s, "<Dbtr>"):]
		dbtr = dbtr[:strings.Index(dbtr, "</Dbtr>")]
		if !strings.Contains(dbtr, tc.want) {
			t.Errorf("kontoinhaber=%q: Dbtr does not contain %s:\n%s", tc.kontoinhaber, tc.want, dbtr)
		}
	}
}

func TestPain001CreditorName_UsesKontoinhaber(t *testing.T) {
	inv := &domain.Invoice{ID: uuid.New(), TotalAmount: -20, PeriodStart: time.Now(), CreatedAt: time.Now()}
	out, err := GeneratePain001(testEEG(), []Pain001Entry{{Invoice: inv, Member: testMember("Max Muster")}}, time.Time{})
	if err != nil {
		t.Fatalf("GeneratePain001: %v", err)
	}
	s := string(out)
	cdtr := s[strings.LastIndex(s, "<Cdtr>"):]
	cdtr = cdtr[:strings.Index(cdtr, "</Cdtr>")]
	if !strings.Contains(cdtr, "<Nm>Max Muster</Nm>") {
		t.Errorf("Cdtr should carry the Kontoinhaber, got:\n%s", cdtr)
	}
}

func TestAccountHolderName_TruncatedToSepaMax70(t *testing.T) {
	long := strings.Repeat("ä", 90)
	got := accountHolderName(testMember(long))
	if n := len([]rune(got)); n != 70 {
		t.Errorf("want 70 runes, got %d", n)
	}
}
