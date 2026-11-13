package sepa

import (
	"bytes"
	"encoding/xml"
	"strconv"
	"strings"
	"time"
)

// Camt053Tx ist eine Einzelbuchung (TxDtls) eines CAMT.053-Kontoauszugs.
type Camt053Tx struct {
	EndToEndID  string
	BookingDate time.Time
	CdtDbtInd   string  // "CRDT" / "DBIT"; "" wenn der Auszug sie nicht angibt
	Amount      float64 // Betrag der Einzelbuchung; 0, wenn nicht bestimmbar
}

// ExtractCamt053Transactions liest alle TxDtls-EndToEndIds samt Buchungsdatum, Soll/Haben-Kennzeichen und
// (soweit bestimmbar) Betrag. ParseCAMT053 fasst Sammelbuchungen zu einer Zeile zusammen — hier wird jede
// Einzelbuchung getrennt geliefert. Gibt nil bei Parse-Fehler zurück (unterscheidbar von "keine Treffer").
func ExtractCamt053Transactions(data []byte) []Camt053Tx {
	type txDtls struct {
		Refs struct {
			EndToEndId string `xml:"EndToEndId"`
		} `xml:"Refs"`
		Amt       string `xml:"Amt"`
		CdtDbtInd string `xml:"CdtDbtInd"`
	}
	type entry struct {
		Amt       string `xml:"Amt"`
		CdtDbtInd string `xml:"CdtDbtInd"`
		BookgDt   struct {
			Dt string `xml:"Dt"`
		} `xml:"BookgDt"`
		NtryDtls struct {
			TxDtls []txDtls `xml:"TxDtls"`
		} `xml:"NtryDtls"`
	}
	type document struct {
		BkToCstmrStmt struct {
			Stmt []struct {
				Ntry []entry `xml:"Ntry"`
			} `xml:"Stmt"`
		} `xml:"BkToCstmrStmt"`
	}

	var doc document
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = false
	if err := decoder.Decode(&doc); err != nil {
		return nil
	}

	parseAmt := func(s string) float64 {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || f < 0 {
			return 0
		}
		return f
	}

	var result []Camt053Tx
	for _, stmt := range doc.BkToCstmrStmt.Stmt {
		for _, e := range stmt.Ntry {
			bookingDate, err := time.Parse("2006-01-02", strings.TrimSpace(e.BookgDt.Dt))
			if err != nil {
				continue
			}
			for _, td := range e.NtryDtls.TxDtls {
				id := strings.TrimSpace(td.Refs.EndToEndId)
				if id == "" {
					continue
				}
				dir := strings.TrimSpace(td.CdtDbtInd)
				if dir == "" {
					dir = strings.TrimSpace(e.CdtDbtInd)
				}
				// Amount: prefer the per-transaction value. The Ntry amount is only a
				// valid fallback when the entry holds exactly one transaction — for
				// batch collections (Sammler) it is the batch total, not the invoice.
				amt := parseAmt(td.Amt)
				if amt == 0 && len(e.NtryDtls.TxDtls) == 1 {
					amt = parseAmt(e.Amt)
				}
				result = append(result, Camt053Tx{
					EndToEndID:  id,
					BookingDate: bookingDate,
					CdtDbtInd:   dir,
					Amount:      amt,
				})
			}
		}
	}
	return result
}
