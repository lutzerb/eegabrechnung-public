package serviceapi

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"

	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	"github.com/lutzerb/eegabrechnung/internal/validate"
)

var (
	bicRe        = regexp.MustCompile(`^[A-Z]{6}[A-Z0-9]{2}([A-Z0-9]{3})?$`)
	creditorIDRe = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{3}[A-Za-z0-9+?/:().,'-]{1,28}$`)
	prefixRe     = regexp.MustCompile(`^[A-Za-z0-9_\-/.]{0,10}$`)
	paymentModes = []string{"sepa_lastschrift", "ueberweisung", "custom", "none"}
	feeModes     = []string{"per_month", "per_invoice"}
)

// ---- Lesen ----

type configView struct {
	Rechnungssteller struct {
		Strasse   string `json:"strasse"`
		Plz       string `json:"plz"`
		Ort       string `json:"ort"`
		UidNummer string `json:"uid_nummer"`
	} `json:"rechnungssteller"`
	Preise struct {
		ArbeitspreisCtKwh        float64 `json:"arbeitspreis_ct_kwh"`
		EinspeiseverguetungCtKwh float64 `json:"einspeiseverguetung_ct_kwh"`
	} `json:"preise"`
	Umsatzsteuer struct {
		UstPflichtig bool    `json:"ust_pflichtig"`
		UstSatzPct   float64 `json:"ust_satz_pct"`
	} `json:"umsatzsteuer"`
	Gebuehren struct {
		FixgebuehrEur                float64 `json:"fixgebuehr_eur"`
		MitgliedsbeitragEur          float64 `json:"mitgliedsbeitrag_eur"`
		ZaehlpunktsgebuehrEur        float64 `json:"zaehlpunktsgebuehr_eur"`
		ServicegebuehrBezugCtKwh     float64 `json:"servicegebuehr_bezug_ct_kwh"`
		ServicegebuehrEinspeisungCtK float64 `json:"servicegebuehr_einspeisung_ct_kwh"`
		FreikontingentKwh            float64 `json:"freikontingent_kwh"`
		RabattPct                    float64 `json:"rabatt_pct"`
		Abrechnung                   string  `json:"abrechnung"`
	} `json:"gebuehren"`
	GutschriftenFuerErzeuger bool `json:"gutschriften_fuer_erzeuger"`
	Nummernkreise            struct {
		RechnungPrefix    string `json:"rechnung_prefix"`
		RechnungStellen   int    `json:"rechnung_stellen"`
		RechnungStart     int    `json:"rechnung_start"`
		GutschriftPrefix  string `json:"gutschrift_prefix"`
		GutschriftStellen int    `json:"gutschrift_stellen"`
	} `json:"nummernkreise"`
	Sepa struct {
		IBAN                 string `json:"iban"`
		BIC                  string `json:"bic"`
		GlaeubigerID         string `json:"glaeubiger_id"`
		VorabinformationTage int    `json:"vorabinformation_tage"`
	} `json:"sepa"`
	Zahlungshinweis struct {
		Modus string `json:"modus"`
		Text  string `json:"text"`
	} `json:"zahlungshinweis"`
	Texte struct {
		Kopf         string `json:"kopf"`
		Nachtext     string `json:"nachtext"`
		Fuss         string `json:"fuss"`
		EmailBetreff string `json:"email_betreff"`
		EmailText    string `json:"email_text"`
	} `json:"texte"`
	UngleichgewichtToleranzPromille float64 `json:"ungleichgewicht_toleranz_promille"`
	Versand                         struct {
		SmtpKonfiguriert bool   `json:"smtp_konfiguriert"`
		Absender         string `json:"absender"`
	} `json:"versand"`
}

type eegView struct {
	eegSummary
	configView
}

func toEEGView(e *domain.EEG) eegView {
	v := eegView{eegSummary: toSummary(*e)}
	c := &v.configView
	c.Rechnungssteller.Strasse, c.Rechnungssteller.Plz, c.Rechnungssteller.Ort, c.Rechnungssteller.UidNummer = e.Strasse, e.Plz, e.Ort, e.UidNummer
	c.Preise.ArbeitspreisCtKwh, c.Preise.EinspeiseverguetungCtKwh = e.EnergyPrice, e.ProducerPrice
	c.Umsatzsteuer.UstPflichtig, c.Umsatzsteuer.UstSatzPct = e.UseVat, e.VatPct
	g := &c.Gebuehren
	g.FixgebuehrEur, g.MitgliedsbeitragEur, g.ZaehlpunktsgebuehrEur = e.MeterFeeEur, e.ParticipationFeeEur, e.ZaehlpunktsGebuehrEur
	g.ServicegebuehrBezugCtKwh, g.ServicegebuehrEinspeisungCtK = e.ServicegebuehrBezugCtKwh, e.ServicegebuehrEinspeisungCtKwh
	g.FreikontingentKwh, g.RabattPct, g.Abrechnung = e.FreeKwh, e.DiscountPct, e.FeeBillingMode
	c.GutschriftenFuerErzeuger = e.GenerateCreditNotes
	n := &c.Nummernkreise
	n.RechnungPrefix, n.RechnungStellen, n.RechnungStart = e.InvoiceNumberPrefix, e.InvoiceNumberDigits, e.InvoiceNumberStart
	n.GutschriftPrefix, n.GutschriftStellen = e.CreditNoteNumberPrefix, e.CreditNoteNumberDigits
	c.Sepa.IBAN, c.Sepa.BIC, c.Sepa.GlaeubigerID, c.Sepa.VorabinformationTage = e.IBAN, e.BIC, e.SepaCreditorID, e.SepaPreNotificationDays
	c.Zahlungshinweis.Modus, c.Zahlungshinweis.Text = e.InvoicePaymentNoticeMode, e.InvoicePaymentNoticeText
	c.Texte.Kopf, c.Texte.Nachtext, c.Texte.Fuss = e.InvoicePreText, e.InvoicePostText, e.InvoiceFooterText
	c.Texte.EmailBetreff, c.Texte.EmailText = e.InvoiceEmailSubject, e.InvoiceEmailBody
	c.UngleichgewichtToleranzPromille = e.EnergyImbalanceThresholdPromille
	c.Versand.SmtpKonfiguriert = e.SMTPHost != "" && e.HasSmtpPassword && e.SMTPFrom != ""
	c.Versand.Absender = e.SMTPFrom
	return v
}

// ---- Ändern (PATCH) ----

// EegConfigPatch: nur angegebene Felder werden geändert; fehlend = unverändert.
// SMTP-/EDA-Zugangsdaten sind bewusst nicht änderbar (werden von uns hinterlegt).
type EegConfigPatch struct {
	DisplayName      *string `json:"display_name"`
	Rechnungssteller *struct {
		Strasse   *string `json:"strasse"`
		Plz       *string `json:"plz"`
		Ort       *string `json:"ort"`
		UidNummer *string `json:"uid_nummer"`
	} `json:"rechnungssteller"`
	Preise *struct {
		ArbeitspreisCtKwh        *float64 `json:"arbeitspreis_ct_kwh"`
		EinspeiseverguetungCtKwh *float64 `json:"einspeiseverguetung_ct_kwh"`
	} `json:"preise"`
	Umsatzsteuer *struct {
		UstPflichtig *bool    `json:"ust_pflichtig"`
		UstSatzPct   *float64 `json:"ust_satz_pct"`
	} `json:"umsatzsteuer"`
	Gebuehren *struct {
		FixgebuehrEur                *float64 `json:"fixgebuehr_eur"`
		MitgliedsbeitragEur          *float64 `json:"mitgliedsbeitrag_eur"`
		ZaehlpunktsgebuehrEur        *float64 `json:"zaehlpunktsgebuehr_eur"`
		ServicegebuehrBezugCtKwh     *float64 `json:"servicegebuehr_bezug_ct_kwh"`
		ServicegebuehrEinspeisungCtK *float64 `json:"servicegebuehr_einspeisung_ct_kwh"`
		FreikontingentKwh            *float64 `json:"freikontingent_kwh"`
		RabattPct                    *float64 `json:"rabatt_pct"`
		Abrechnung                   *string  `json:"abrechnung"`
	} `json:"gebuehren"`
	GutschriftenFuerErzeuger *bool `json:"gutschriften_fuer_erzeuger"`
	Nummernkreise            *struct {
		RechnungPrefix    *string `json:"rechnung_prefix"`
		RechnungStellen   *int    `json:"rechnung_stellen"`
		RechnungStart     *int    `json:"rechnung_start"`
		GutschriftPrefix  *string `json:"gutschrift_prefix"`
		GutschriftStellen *int    `json:"gutschrift_stellen"`
	} `json:"nummernkreise"`
	Sepa *struct {
		IBAN                 *string `json:"iban"`
		BIC                  *string `json:"bic"`
		GlaeubigerID         *string `json:"glaeubiger_id"`
		VorabinformationTage *int    `json:"vorabinformation_tage"`
	} `json:"sepa"`
	Zahlungshinweis *struct {
		Modus *string `json:"modus"`
		Text  *string `json:"text"`
	} `json:"zahlungshinweis"`
	Texte *struct {
		Kopf         *string `json:"kopf"`
		Nachtext     *string `json:"nachtext"`
		Fuss         *string `json:"fuss"`
		EmailBetreff *string `json:"email_betreff"`
		EmailText    *string `json:"email_text"`
	} `json:"texte"`
	UngleichgewichtToleranzPromille *float64 `json:"ungleichgewicht_toleranz_promille"`
}

// applyConfigPatch wendet den Patch auf eine Kopie der EEG an und prüft ihn. invoiceCount ist die Zahl
// bereits vorhandener Rechnungen: danach dürfen Präfix/Stellen nicht mehr geändert und der Startwert nur
// erhöht werden (lückenlose, eindeutige Nummern).
func applyConfigPatch(cur domain.EEG, p EegConfigPatch, invoiceCount int) (domain.EEG, []FieldError) {
	e := cur
	var errs []FieldError
	add := func(f, m string) { errs = append(errs, FieldError{Field: f, Message: m}) }
	text := func(field string, v *string, dst *string, max int) {
		if v == nil {
			return
		}
		s := strings.TrimSpace(*v)
		if len(s) > max {
			add(field, fmt.Sprintf("höchstens %d Zeichen", max))
			return
		}
		*dst = s
	}
	line := func(field string, v *string, dst *string, max int) {
		if v == nil {
			return
		}
		text(field, ptrOf(clean(*v)), dst, max)
	}
	num := func(field string, v *float64, dst *float64, max float64) {
		if v == nil {
			return
		}
		if math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > max {
			add(field, fmt.Sprintf("muss zwischen 0 und %g liegen", max))
			return
		}
		*dst = *v
	}

	line("display_name", p.DisplayName, &e.DisplayName, 200)
	if r := p.Rechnungssteller; r != nil {
		line("rechnungssteller.strasse", r.Strasse, &e.Strasse, 200)
		line("rechnungssteller.plz", r.Plz, &e.Plz, 20)
		line("rechnungssteller.ort", r.Ort, &e.Ort, 200)
		if r.UidNummer != nil {
			u := strings.ToUpper(strings.ReplaceAll(clean(*r.UidNummer), " ", ""))
			text("rechnungssteller.uid_nummer", &u, &e.UidNummer, 20)
		}
	}
	if x := p.Preise; x != nil {
		num("preise.arbeitspreis_ct_kwh", x.ArbeitspreisCtKwh, &e.EnergyPrice, maxPriceCt)
		num("preise.einspeiseverguetung_ct_kwh", x.EinspeiseverguetungCtKwh, &e.ProducerPrice, maxPriceCt)
	}
	if x := p.Umsatzsteuer; x != nil {
		if x.UstPflichtig != nil {
			e.UseVat = *x.UstPflichtig
		}
		num("umsatzsteuer.ust_satz_pct", x.UstSatzPct, &e.VatPct, 100)
	}
	if g := p.Gebuehren; g != nil {
		num("gebuehren.fixgebuehr_eur", g.FixgebuehrEur, &e.MeterFeeEur, 1e6)
		num("gebuehren.mitgliedsbeitrag_eur", g.MitgliedsbeitragEur, &e.ParticipationFeeEur, 1e6)
		num("gebuehren.zaehlpunktsgebuehr_eur", g.ZaehlpunktsgebuehrEur, &e.ZaehlpunktsGebuehrEur, 1e6)
		num("gebuehren.servicegebuehr_bezug_ct_kwh", g.ServicegebuehrBezugCtKwh, &e.ServicegebuehrBezugCtKwh, maxPriceCt)
		num("gebuehren.servicegebuehr_einspeisung_ct_kwh", g.ServicegebuehrEinspeisungCtK, &e.ServicegebuehrEinspeisungCtKwh, maxPriceCt)
		num("gebuehren.freikontingent_kwh", g.FreikontingentKwh, &e.FreeKwh, 1e9)
		num("gebuehren.rabatt_pct", g.RabattPct, &e.DiscountPct, 100)
		if g.Abrechnung != nil {
			if !oneOf(*g.Abrechnung, feeModes) {
				add("gebuehren.abrechnung", "erlaubt: per_month, per_invoice")
			} else {
				e.FeeBillingMode = *g.Abrechnung
			}
		}
	}
	if p.GutschriftenFuerErzeuger != nil {
		e.GenerateCreditNotes = *p.GutschriftenFuerErzeuger
	}
	if n := p.Nummernkreise; n != nil {
		locked := func(field string) {
			add(field, "nach der ersten Rechnung nicht mehr änderbar (nur rechnung_start darf erhöht werden)")
		}
		if n.RechnungPrefix != nil {
			if !prefixRe.MatchString(*n.RechnungPrefix) {
				add("nummernkreise.rechnung_prefix", "höchstens 10 Zeichen aus A–Z a–z 0–9 _ - / .")
			} else if invoiceCount > 0 && *n.RechnungPrefix != cur.InvoiceNumberPrefix {
				locked("nummernkreise.rechnung_prefix")
			} else {
				e.InvoiceNumberPrefix = *n.RechnungPrefix
			}
		}
		if n.RechnungStellen != nil {
			if *n.RechnungStellen < 1 || *n.RechnungStellen > 10 {
				add("nummernkreise.rechnung_stellen", "1 bis 10")
			} else if invoiceCount > 0 && *n.RechnungStellen != cur.InvoiceNumberDigits {
				locked("nummernkreise.rechnung_stellen")
			} else {
				e.InvoiceNumberDigits = *n.RechnungStellen
			}
		}
		if n.RechnungStart != nil {
			if *n.RechnungStart < 1 || *n.RechnungStart > 999999999 {
				add("nummernkreise.rechnung_start", "1 bis 999999999")
			} else if invoiceCount > 0 && *n.RechnungStart < cur.InvoiceNumberStart {
				add("nummernkreise.rechnung_start", "darf nach der ersten Rechnung nur erhöht werden")
			} else {
				e.InvoiceNumberStart = *n.RechnungStart
			}
		}
		if n.GutschriftPrefix != nil {
			if !prefixRe.MatchString(*n.GutschriftPrefix) {
				add("nummernkreise.gutschrift_prefix", "höchstens 10 Zeichen aus A–Z a–z 0–9 _ - / .")
			} else if invoiceCount > 0 && *n.GutschriftPrefix != cur.CreditNoteNumberPrefix {
				locked("nummernkreise.gutschrift_prefix")
			} else {
				e.CreditNoteNumberPrefix = *n.GutschriftPrefix
			}
		}
		if n.GutschriftStellen != nil {
			if *n.GutschriftStellen < 1 || *n.GutschriftStellen > 10 {
				add("nummernkreise.gutschrift_stellen", "1 bis 10")
			} else if invoiceCount > 0 && *n.GutschriftStellen != cur.CreditNoteNumberDigits {
				locked("nummernkreise.gutschrift_stellen")
			} else {
				e.CreditNoteNumberDigits = *n.GutschriftStellen
			}
		}
	}
	if s := p.Sepa; s != nil {
		if s.IBAN != nil {
			iban := NormalizeIBAN(*s.IBAN)
			if iban != "" && !validate.IBAN(iban) {
				add("sepa.iban", "ungültige IBAN (AT/DE, Prüfsumme)")
			} else {
				e.IBAN = iban
			}
		}
		if s.BIC != nil {
			bic := strings.ToUpper(strings.ReplaceAll(*s.BIC, " ", ""))
			if bic != "" && !bicRe.MatchString(bic) {
				add("sepa.bic", "ungültige BIC")
			} else {
				e.BIC = bic
			}
		}
		if s.GlaeubigerID != nil {
			id := strings.ToUpper(strings.ReplaceAll(*s.GlaeubigerID, " ", ""))
			if id != "" && !creditorIDRe.MatchString(id) {
				add("sepa.glaeubiger_id", "ungültige Gläubiger-ID (z. B. AT12ZZZ00000000001)")
			} else {
				e.SepaCreditorID = id
			}
		}
		if s.VorabinformationTage != nil {
			if *s.VorabinformationTage < 1 || *s.VorabinformationTage > 30 {
				add("sepa.vorabinformation_tage", "1 bis 30")
			} else {
				e.SepaPreNotificationDays = *s.VorabinformationTage
			}
		}
	}
	if z := p.Zahlungshinweis; z != nil {
		if z.Modus != nil {
			if !oneOf(*z.Modus, paymentModes) {
				add("zahlungshinweis.modus", "erlaubt: "+strings.Join(paymentModes, ", "))
			} else {
				e.InvoicePaymentNoticeMode = *z.Modus
			}
		}
		text("zahlungshinweis.text", z.Text, &e.InvoicePaymentNoticeText, 2000)
		if e.InvoicePaymentNoticeMode == "custom" && strings.TrimSpace(e.InvoicePaymentNoticeText) == "" {
			add("zahlungshinweis.text", "bei modus custom erforderlich")
		}
	}
	if t := p.Texte; t != nil {
		text("texte.kopf", t.Kopf, &e.InvoicePreText, 5000)
		text("texte.nachtext", t.Nachtext, &e.InvoicePostText, 5000)
		text("texte.fuss", t.Fuss, &e.InvoiceFooterText, 5000)
		line("texte.email_betreff", t.EmailBetreff, &e.InvoiceEmailSubject, 200)
		text("texte.email_text", t.EmailText, &e.InvoiceEmailBody, 10000)
	}
	num("ungleichgewicht_toleranz_promille", p.UngleichgewichtToleranzPromille, &e.EnergyImbalanceThresholdPromille, 1000)
	return e, errs
}

func ptrOf(s string) *string { return &s }

// ---- Handler ----

func (d *Deps) getEEGConfig(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, toEEGView(eeg))
}

func (d *Deps) patchEEG(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	var patch EegConfigPatch
	if !DecodeJSON(w, r, &patch) {
		return
	}
	n, err := d.Master.EEGs.CountInvoices(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	updated, errs := applyConfigPatch(*eeg, patch, n)
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	if err := d.Master.EEGs.Update(r.Context(), &updated); err != nil {
		if c, ok := repository.IsUniqueViolation(err); ok {
			WriteProblem(w, r, http.StatusConflict, CodeConflict, "Konflikt", "Eindeutigkeit verletzt ("+c+")")
			return
		}
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	fresh, err := d.Master.EEGs.GetByID(r.Context(), eeg.ID, eeg.OrganizationID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	writeJSON(w, http.StatusOK, toEEGView(fresh))
}
