package serviceapi

import (
	"testing"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func sp(s string) *string   { return &s }
func ip(i int) *int         { return &i }
func fp(f float64) *float64 { return &f }

func baseEEG() domain.EEG {
	return domain.EEG{Name: "E", InvoiceNumberPrefix: "RE", InvoiceNumberDigits: 5, InvoiceNumberStart: 10,
		CreditNoteNumberPrefix: "GS", CreditNoteNumberDigits: 5, FeeBillingMode: "per_month", EnergyPrice: 10}
}

func TestPatchEmptyIsNoop(t *testing.T) {
	cur := baseEEG()
	got, errs := applyConfigPatch(cur, EegConfigPatch{}, 3)
	if len(errs) > 0 || got.EnergyPrice != cur.EnergyPrice || got.InvoiceNumberPrefix != "RE" {
		t.Fatalf("%v %+v", errs, got)
	}
}

func TestPatchAppliesOnlyGivenFields(t *testing.T) {
	cur := baseEEG()
	var p EegConfigPatch
	p.Preise = &struct {
		ArbeitspreisCtKwh        *float64 `json:"arbeitspreis_ct_kwh"`
		EinspeiseverguetungCtKwh *float64 `json:"einspeiseverguetung_ct_kwh"`
	}{ArbeitspreisCtKwh: fp(14.5)}
	got, errs := applyConfigPatch(cur, p, 0)
	if len(errs) > 0 || got.EnergyPrice != 14.5 || got.ProducerPrice != cur.ProducerPrice {
		t.Fatalf("%v %+v", errs, got)
	}
	if cur.EnergyPrice != 10 {
		t.Fatal("input must not be mutated")
	}
}

func TestPatchValidation(t *testing.T) {
	type sepaT = struct {
		IBAN                 *string `json:"iban"`
		BIC                  *string `json:"bic"`
		GlaeubigerID         *string `json:"glaeubiger_id"`
		VorabinformationTage *int    `json:"vorabinformation_tage"`
	}
	p := EegConfigPatch{Sepa: &sepaT{IBAN: sp("AT00 0000 0000 0000 0000"), BIC: sp("XX"), GlaeubigerID: sp("123"), VorabinformationTage: ip(0)}}
	_, errs := applyConfigPatch(baseEEG(), p, 0)
	if got := errFields(errs); got != "sepa.iban,sepa.bic,sepa.glaeubiger_id,sepa.vorabinformation_tage" {
		t.Fatalf("got %q", got)
	}
	ok := EegConfigPatch{Sepa: &sepaT{IBAN: sp("AT61 1904 3002 3457 3201"), BIC: sp("bkauatww"), GlaeubigerID: sp("AT12ZZZ00000000001"), VorabinformationTage: ip(14)}}
	got, errs := applyConfigPatch(baseEEG(), ok, 0)
	if len(errs) > 0 || got.IBAN != "AT611904300234573201" || got.BIC != "BKAUATWW" || got.SepaPreNotificationDays != 14 {
		t.Fatalf("%v %+v", errs, got)
	}
}

type numT = struct {
	RechnungPrefix    *string `json:"rechnung_prefix"`
	RechnungStellen   *int    `json:"rechnung_stellen"`
	RechnungStart     *int    `json:"rechnung_start"`
	GutschriftPrefix  *string `json:"gutschrift_prefix"`
	GutschriftStellen *int    `json:"gutschrift_stellen"`
}

func TestPatchNumberRangeLockedAfterFirstInvoice(t *testing.T) {
	// ohne Rechnungen frei änderbar
	got, errs := applyConfigPatch(baseEEG(), EegConfigPatch{Nummernkreise: &numT{RechnungPrefix: sp("R"), RechnungStellen: ip(6), RechnungStart: ip(1)}}, 0)
	if len(errs) > 0 || got.InvoiceNumberPrefix != "R" || got.InvoiceNumberDigits != 6 || got.InvoiceNumberStart != 1 {
		t.Fatalf("%v %+v", errs, got)
	}
	// mit Rechnungen: Präfix/Stellen gesperrt, Start nur erhöhen
	_, errs = applyConfigPatch(baseEEG(), EegConfigPatch{Nummernkreise: &numT{RechnungPrefix: sp("R"), RechnungStellen: ip(6), RechnungStart: ip(5), GutschriftPrefix: sp("G")}}, 1)
	if got := errFields(errs); got != "nummernkreise.rechnung_prefix,nummernkreise.rechnung_stellen,nummernkreise.rechnung_start,nummernkreise.gutschrift_prefix" {
		t.Fatalf("got %q", got)
	}
	// gleicher Wert ist kein Änderungsversuch; erhöhter Start erlaubt
	got, errs = applyConfigPatch(baseEEG(), EegConfigPatch{Nummernkreise: &numT{RechnungPrefix: sp("RE"), RechnungStart: ip(500)}}, 7)
	if len(errs) > 0 || got.InvoiceNumberStart != 500 {
		t.Fatalf("%v %+v", errs, got)
	}
}

func TestPatchPaymentNoticeCustomNeedsText(t *testing.T) {
	type zT = struct {
		Modus *string `json:"modus"`
		Text  *string `json:"text"`
	}
	_, errs := applyConfigPatch(baseEEG(), EegConfigPatch{Zahlungshinweis: &zT{Modus: sp("custom")}}, 0)
	if errFields(errs) != "zahlungshinweis.text" {
		t.Fatalf("%v", errs)
	}
	_, errs = applyConfigPatch(baseEEG(), EegConfigPatch{Zahlungshinweis: &zT{Modus: sp("bogus")}}, 0)
	if errFields(errs) != "zahlungshinweis.modus" {
		t.Fatalf("%v", errs)
	}
}

func TestPatchRanges(t *testing.T) {
	type gT = struct {
		FixgebuehrEur                *float64 `json:"fixgebuehr_eur"`
		MitgliedsbeitragEur          *float64 `json:"mitgliedsbeitrag_eur"`
		ZaehlpunktsgebuehrEur        *float64 `json:"zaehlpunktsgebuehr_eur"`
		ServicegebuehrBezugCtKwh     *float64 `json:"servicegebuehr_bezug_ct_kwh"`
		ServicegebuehrEinspeisungCtK *float64 `json:"servicegebuehr_einspeisung_ct_kwh"`
		FreikontingentKwh            *float64 `json:"freikontingent_kwh"`
		RabattPct                    *float64 `json:"rabatt_pct"`
		Abrechnung                   *string  `json:"abrechnung"`
	}
	_, errs := applyConfigPatch(baseEEG(), EegConfigPatch{Gebuehren: &gT{FixgebuehrEur: fp(-1), RabattPct: fp(120), Abrechnung: sp("weekly")}}, 0)
	if got := errFields(errs); got != "gebuehren.fixgebuehr_eur,gebuehren.rabatt_pct,gebuehren.abrechnung" {
		t.Fatalf("got %q", got)
	}
	_, errs = applyConfigPatch(baseEEG(), EegConfigPatch{UngleichgewichtToleranzPromille: fp(-5)}, 0)
	if errFields(errs) != "ungleichgewicht_toleranz_promille" {
		t.Fatalf("%v", errs)
	}
}
