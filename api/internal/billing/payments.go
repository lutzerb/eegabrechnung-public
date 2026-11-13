package billing

import (
	"fmt"
	"strings"

	"context"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/sepa"
)

// Camt053Result zählt die Ergebnisse eines Kontoauszug-Abgleichs.
type Camt053Result struct {
	Matched           int `json:"matched"`
	NotFound          int `json:"not_found"`
	AlreadyPaid       int `json:"already_paid"`
	DirectionMismatch int `json:"direction_mismatch"`
	AmountMismatch    int `json:"amount_mismatch"`
	// MatchedIDs: die als bezahlt markierten Rechnungen (für Ereignisse), nicht Teil der JSON-Antwort.
	MatchedIDs []uuid.UUID `json:"-"`
}

// ErrCamtParse: die Datei ist kein lesbarer CAMT-Auszug.
var ErrCamtParse = fmt.Errorf("camt parse error")

// ApplyCAMT053 gleicht einen CAMT.053-Kontoauszug mit den Rechnungen der EEG ab (EndToEndId = Rechnungs-UUID
// ohne Bindestriche) und markiert Treffer als bezahlt (paid_at = Buchungsdatum). Richtung (Rechnung = Eingang,
// Gutschrift/negativer Saldo = Ausgang) und Betrag (Toleranz 0,01 €) werden geprüft: eine Rücklastschrift mit
// derselben EndToEndId darf die Rechnung nicht als bezahlt markieren.
func (s *Service) ApplyCAMT053(ctx context.Context, eegID uuid.UUID, data []byte) (*Camt053Result, error) {
	txs := sepa.ExtractCamt053Transactions(data)
	if txs == nil {
		return nil, ErrCamtParse
	}
	res := &Camt053Result{}
	for _, tx := range txs {
		normalized := strings.ReplaceAll(tx.EndToEndID, "-", "")
		if len(normalized) != 32 {
			res.NotFound++
			continue
		}
		withDashes := normalized[0:8] + "-" + normalized[8:12] + "-" + normalized[12:16] + "-" + normalized[16:20] + "-" + normalized[20:32]
		invoiceID, err := uuid.Parse(withDashes)
		if err != nil {
			res.NotFound++
			continue
		}
		inv, err := s.invoiceRepo.GetByID(ctx, invoiceID)
		if err != nil || inv.EegID != eegID {
			res.NotFound++
			continue
		}
		if inv.Status == "cancelled" {
			res.NotFound++ // stornierte Dokumente werden nicht als bezahlt markiert
			continue
		}
		if inv.Status == "paid" {
			res.AlreadyPaid++
			continue
		}
		expectedDir := "CRDT"
		if inv.TotalAmount < 0 || inv.DocumentType == "credit_note" {
			expectedDir = "DBIT"
		}
		if tx.CdtDbtInd != "" && tx.CdtDbtInd != expectedDir {
			res.DirectionMismatch++
			continue
		}
		if tx.Amount > 0 {
			expected := inv.TotalAmount
			if expected < 0 {
				expected = -expected
			}
			if diff := tx.Amount - expected; diff > 0.01 || diff < -0.01 {
				res.AmountMismatch++
				continue
			}
		}
		if err := s.invoiceRepo.SetPaid(ctx, invoiceID, tx.BookingDate); err != nil {
			continue
		}
		res.Matched++
		res.MatchedIDs = append(res.MatchedIDs, invoiceID)
	}
	return res, nil
}

// Camt054Result zählt die Ergebnisse eines Rücklastschrift-Imports.
type Camt054Result struct {
	Matched         int         `json:"matched"`
	NotFound        int         `json:"not_found"`
	AlreadyReturned int         `json:"already_returned"`
	MatchedIDs      []uuid.UUID `json:"-"`
}

// ApplyCAMT054 erfasst Rücklastschriften aus einem CAMT.054 (Zuordnung über EndToEndId = Rechnungs-UUID).
func (s *Service) ApplyCAMT054(ctx context.Context, eegID uuid.UUID, data []byte) (*Camt054Result, error) {
	entries, err := sepa.ParseCamt054(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCamtParse, err)
	}
	res := &Camt054Result{}
	for _, e := range entries {
		invoiceID, err := uuid.Parse(e.EndToEndID)
		if err != nil {
			res.NotFound++
			continue
		}
		inv, err := s.invoiceRepo.GetByID(ctx, invoiceID)
		if err != nil || inv.EegID != eegID {
			res.NotFound++
			continue
		}
		if inv.SepaReturnAt != nil {
			res.AlreadyReturned++
			continue
		}
		if err := s.invoiceRepo.SetSepaReturn(ctx, invoiceID, e.BookingDate, e.ReasonCode, e.AdditionalInfo); err != nil {
			continue
		}
		res.Matched++
		res.MatchedIDs = append(res.MatchedIDs, invoiceID)
	}
	return res, nil
}
