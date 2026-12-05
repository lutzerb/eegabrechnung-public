package invoice

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func testEmailFixtures() (*domain.Invoice, *domain.EEG, *domain.Member) {
	nr := 7
	inv := &domain.Invoice{
		ID:             uuid.New(),
		InvoiceNumber:  &nr,
		DocumentType:   "invoice",
		PeriodStart:    time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		PeriodEnd:      time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC),
		TotalAmount:    12.5,
		ConsumptionKwh: 100,
	}
	return inv, &domain.EEG{Name: "Test EEG"}, &domain.Member{Name1: "Max", Name2: "Muster"}
}

func TestRenderInvoiceEmailNoteDefaultBody(t *testing.T) {
	inv, eeg, member := testEmailFixtures()
	_, plain := RenderInvoiceEmail(inv, eeg, member, "", "")
	_, withNote := RenderInvoiceEmail(inv, eeg, member, "", "  Wichtiger Hinweis  ")

	if strings.Contains(plain, "Wichtiger Hinweis") {
		t.Fatal("empty note must not change the body")
	}
	if !strings.Contains(withNote, "PDF.\n\nWichtiger Hinweis\n\nMit freundlichen Grüßen") {
		t.Fatalf("note not inserted before sign-off:\n%s", withNote)
	}
	if strings.Replace(withNote, "Wichtiger Hinweis\n\n", "", 1) != plain {
		t.Fatal("body differs from plain beyond the inserted note")
	}
}

func TestRenderInvoiceEmailNoteCustomTemplate(t *testing.T) {
	inv, eeg, member := testEmailFixtures()

	eeg.InvoiceEmailBody = "Hallo {{name}},\n\n{{anmerkung}}\n\nBetrag {{betrag}}"
	_, body := RenderInvoiceEmail(inv, eeg, member, "", "Hinweis X")
	if strings.Count(body, "Hinweis X") != 1 || !strings.Contains(body, "Hallo Max Muster,\n\nHinweis X\n\nBetrag") {
		t.Fatalf("placeholder not replaced in place:\n%s", body)
	}

	eeg.InvoiceEmailBody = "Hallo {{name}},\n\nBetrag {{betrag}}\n\nMit freundlichen Grüßen\nEEG"
	_, body = RenderInvoiceEmail(inv, eeg, member, "", "Hinweis X")
	if body != "Hallo Max Muster,\n\nBetrag "+formatAmount(inv.TotalAmount)+"\n\nHinweis X\n\nMit freundlichen Grüßen\nEEG" {
		t.Fatalf("note without placeholder not inserted before sign-off:\n%s", body)
	}
}

// Reverse-Charge-Mitglied: Zahlungshinweis und Gesamtbetrag müssen denselben Saldo nennen.
func TestPaymentNoticeMatchesGesamtbetragReverseCharge(t *testing.T) {
	inv, eeg, member := testEmailFixtures()
	member.UidNummer = "ATU12345678"
	inv.TotalAmount = -113.32
	inv.GenerationVatAmount = 28.05

	if got := paymentNoticeText(inv, eeg, member, false); !strings.Contains(got, formatAmount(85.27)) {
		t.Fatalf("notice uses raw total instead of saldo: %s", got)
	}
	if got := gesamtbetragLine(inv, member, false); !strings.Contains(got, formatAmount(85.27)) {
		t.Fatalf("gesamtbetrag line: %s", got)
	}
}

// Titel: {{name}} und die Standard-Anrede enthalten ihn, {{titel}} einzeln.
func TestRenderInvoiceEmailTitel(t *testing.T) {
	inv, eeg, member := testEmailFixtures()
	member.Titel = "Dipl.-Ing."
	_, plain := RenderInvoiceEmail(inv, eeg, member, "", "")
	if !strings.Contains(plain, "Sehr geehrte/r Dipl.-Ing. Max Muster,") {
		t.Fatalf("Standard-Anrede ohne Titel:\n%s", plain)
	}
	eeg.InvoiceEmailBody = "Hallo {{name}} – {{titel}}|{{vorname}}|{{nachname}}"
	_, body := RenderInvoiceEmail(inv, eeg, member, "", "")
	if !strings.HasPrefix(body, "Hallo Dipl.-Ing. Max Muster – Dipl.-Ing.|Max|Muster") {
		t.Fatalf("Platzhalter falsch:\n%s", body)
	}
	member.Titel = ""
	_, body = RenderInvoiceEmail(inv, eeg, member, "", "")
	if !strings.HasPrefix(body, "Hallo Max Muster – |Max|Muster") {
		t.Fatalf("ohne Titel:\n%s", body)
	}
}
