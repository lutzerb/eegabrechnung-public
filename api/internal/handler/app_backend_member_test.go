package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func TestNewAppBackendEEG(t *testing.T) {
	e := &domain.EEG{ID: uuid.New(), Name: "Erneuerbare-Energie-Gemeinschaft Musterdorf", DisplayName: "EEG Musterdorf",
		GemeinschaftTyp: "RC_R", IsDemo: true, PortalBaseURL: "https://portal.example.test/irgendwo"}
	got := newAppBackendEEG(e)
	if got.Name != "EEG Musterdorf" || got.LegalName != e.Name || got.GemeinschaftTyp != "RC_R" || !got.IsDemo {
		t.Errorf("unexpected %+v", got)
	}
	if got.PortalURL != "https://portal.example.test/portal" {
		t.Errorf("portal url %q", got.PortalURL)
	}
	e.DisplayName, e.PortalBaseURL = "", ""
	if got := newAppBackendEEG(e); got.Name != e.Name || got.PortalURL != "" {
		t.Errorf("fallbacks %+v", got)
	}
}

func TestNewAppBackendMemberProfileLeavesOutSensitiveFields(t *testing.T) {
	m := &domain.Member{ID: uuid.New(), MitgliedsNr: "M001", Name1: "Muster", Name2: "Max", Email: "max@example.test",
		Status: "ACTIVE", BusinessRole: "privat", IBAN: "AT000000000000000000", Strasse: "Hauptstraße 1",
		Plz: "PLZ-X", Ort: "Hintertupfing", UidNummer: "ATU00000000", SepaMandateText: "Mandat", Kundenkonto: "K-1"}
	e := &domain.EEG{ID: uuid.New(), Name: "EEG Musterdorf", PortalShowCommunityStats: true}
	p := newAppBackendMemberProfile(m, e, true, nil)
	if p.MemberRef != m.ID || p.MemberNo != "M001" || p.EEG.ID != e.ID || !p.Features.CommunityStats || !p.Features.LoadPeaks {
		t.Errorf("unexpected %+v", p)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, bad := range []string{"iban", "AT000000", "strasse", "Hauptstraße", "PLZ-X", "Hintertupfing", "uid", "ATU0", "sepa", "Mandat", "kundenkonto", "K-1"} {
		if strings.Contains(strings.ToLower(s), strings.ToLower(bad)) {
			t.Errorf("profile must not contain %q: %s", bad, s)
		}
	}
	if !strings.Contains(s, `"meter_points":[]`) {
		t.Errorf("meter_points must be an empty array, not null: %s", s)
	}
}

func TestNewAppBackendInvoiceLeavesOutPathsAndNotes(t *testing.T) {
	n := 7
	i := &domain.Invoice{ID: uuid.New(), Status: "sent", InvoiceNumber: &n, PdfPath: "/data/invoices/x/1.pdf",
		StornoPdfPath: "/data/invoices/x/s.pdf", SepaReturnReason: "AC04", SepaReturnNote: "interne Notiz"}
	got := newAppBackendInvoice(i)
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, bad := range []string{"/data/", "pdf_path", "AC04", "interne Notiz", "sepa_return_reason", "sepa_return_note"} {
		if strings.Contains(s, bad) {
			t.Errorf("invoice must not contain %q: %s", bad, s)
		}
	}
	if !got.HasPDF || got.Status != "sent" || !strings.Contains(s, `"invoice_number":7`) {
		t.Errorf("unexpected %s", s)
	}
	if newAppBackendInvoice(&domain.Invoice{}).HasPDF {
		t.Error("has_pdf without a PDF")
	}
}
