package billing

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
)

// FinalizeRun schließt einen Entwurf ab und markiert reservierte Werbeboni als angewendet.
// Gemeinsam genutzt von der Oberfläche (JWT) und der Service-API.
func (s *Service) FinalizeRun(ctx context.Context, runID uuid.UUID) error {
	if err := s.billingRunRepo.Finalize(ctx, runID); err != nil {
		return err
	}
	// Best effort: der Lauf ist so oder so abgeschlossen.
	if s.referralBonusRepo != nil {
		if err := s.referralBonusRepo.MarkAppliedForBillingRun(ctx, runID); err != nil {
			slog.Error("failed to mark referral bonuses applied", "error", err, "billing_run_id", runID)
		}
	}
	return nil
}

// CancelRun storniert einen finalisierten Lauf: erzeugt Storno-PDFs für alle nicht bezahlten Rechnungen
// und setzt Lauf und Rechnungen auf 'cancelled'. Draft-Läufe und bereits stornierte werden vom Repository
// abgewiesen; der Aufrufer sollte den Status vorher prüfen, damit keine unnötigen PDFs entstehen.
func (s *Service) CancelRun(ctx context.Context, eeg *domain.EEG, runID uuid.UUID) error {
	invoiceIDs, err := s.billingRunRepo.ListNonPaidInvoiceIDs(ctx, runID)
	if err != nil {
		return fmt.Errorf("list invoices: %w", err)
	}
	for _, invID := range invoiceIDs {
		inv, err := s.invoiceRepo.GetByID(ctx, invID)
		if err != nil {
			continue
		}
		member, err := s.memberRepo.GetByID(ctx, inv.MemberID)
		if err != nil {
			continue
		}
		var pdfData []byte
		if eeg.InvoiceDesign == "individuell" {
			pdfData, err = invoice.GenerateStornorechnungThemed(inv, eeg, member, invoice.ThemeFromEEG(eeg))
		} else {
			pdfData, err = invoice.GenerateStornorechnung(inv, eeg, member)
		}
		if err != nil {
			slog.Warn("storno PDF generation failed", "invoice_id", invID, "error", err)
			continue
		}
		pdfDir := filepath.Join(s.cfg.InvoiceDir, eeg.ID.String(), "storno")
		if err := os.MkdirAll(pdfDir, 0o755); err != nil {
			slog.Warn("storno dir", "dir", pdfDir, "error", err)
			continue
		}
		pdfPath := filepath.Join(pdfDir, invID.String()+".pdf")
		if err := os.WriteFile(pdfPath, pdfData, 0o644); err != nil {
			slog.Warn("storno PDF write", "path", pdfPath, "error", err)
			continue
		}
		_ = s.invoiceRepo.UpdateStornoPdfPath(ctx, invID, pdfPath)
	}
	return s.billingRunRepo.Cancel(ctx, runID)
}
