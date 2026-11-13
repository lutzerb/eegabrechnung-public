package billing

import (
	"fmt"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
)

// lineInput bündelt die Beträge und Mengen, aus denen RunBilling eine Rechnung zusammensetzt.
// Alle Werte sind bereits berechnet — buildInvoiceLines rechnet nichts neu, sondern bildet sie nur
// als Positionen ab (damit die Summe der Positionen exakt der Rechnung entspricht).
type lineInput struct {
	EffectiveConsumptionKwh float64 // Bezug nach Freikontingent/Rabatt
	GrossConsumptionKwh     float64
	FreeKwh, DiscountPct    float64
	EnergyOnlyNet           float64 // Arbeitspreis Bezug netto (nach Freikontingent/Rabatt)
	EnergyPriceCt           float64
	Monthly                 []invoice.MonthlyKwh // nur bei mehrmonatigem Zeitraum auswerten
	MeterFee                float64
	MeterFeeTotal           float64
	ParticipationFee        float64
	ParticipationFeeTotal   float64
	FeeMonths               int
	ZpFee                   float64
	ZpCount                 int
	ZpFeeTotal              float64
	ExtraMeters             []invoice.ExtraMeterLine
	ServiceBezugKwh         float64
	ServiceBezugCtKwh       float64
	ServiceBezugTotal       float64
	ServiceEinspKwh         float64
	ServiceEinspCtKwh       float64
	ServiceEinspTotal       float64
	GenerationKwh           float64
	GenerationCredit        float64
	ProducerPriceCt         float64
	ConsumptionVatPct       float64
	GenerationVatPct        float64
	Werbebonus              float64
	PeriodStart, PeriodEnd  time.Time
}

func fp(v float64) *float64 { return &v }

// buildInvoiceLines erzeugt die strukturierten Positionen. Bezug-Positionen tragen die EEG-USt,
// Einspeisung die mitgliedsspezifische; Gutschrift-Positionen sind negativ.
func buildInvoiceLines(in lineInput) []domain.InvoiceLine {
	var lines []domain.InvoiceLine
	cons := func(l domain.InvoiceLine) {
		l.Side, l.VatPct = "consumption", in.ConsumptionVatPct
		l.VatAmount = l.NetAmount * in.ConsumptionVatPct / 100
		lines = append(lines, l)
	}

	// Arbeitspreis Bezug — bei mehreren Monaten je Monat (eigener Durchschnittspreis), sonst eine Zeile
	if in.EffectiveConsumptionKwh > 0 || in.EnergyOnlyNet != 0 {
		if len(in.Monthly) > 1 {
			for _, m := range in.Monthly {
				if m.ConsumptionKwh == 0 && m.ConsumptionKwh*m.EnergyPriceCt == 0 {
					continue
				}
				from := time.Date(m.Month.Year(), m.Month.Month(), 1, 0, 0, 0, 0, time.UTC)
				to := from.AddDate(0, 1, -1)
				cons(domain.InvoiceLine{
					Kind: "energy_consumption", Description: fmt.Sprintf("Strombezug %s", m.Month.Format("01/2006")),
					Quantity: fp(m.ConsumptionKwh), Unit: "kWh", UnitPrice: fp(m.EnergyPriceCt), UnitPriceUnit: "ct/kWh",
					NetAmount: m.ConsumptionKwh * m.EnergyPriceCt / 100, PeriodFrom: &from, PeriodTo: &to,
					Meta: map[string]any{"month": m.Month.Format("2006-01")},
				})
			}
		} else {
			cons(domain.InvoiceLine{
				Kind: "energy_consumption", Description: "Strombezug aus der Gemeinschaft",
				Quantity: fp(in.EffectiveConsumptionKwh), Unit: "kWh", UnitPrice: fp(in.EnergyPriceCt), UnitPriceUnit: "ct/kWh",
				NetAmount: in.EnergyOnlyNet, PeriodFrom: &in.PeriodStart, PeriodTo: &in.PeriodEnd,
				Meta: map[string]any{"gross_kwh": in.GrossConsumptionKwh, "free_kwh": in.FreeKwh, "discount_pct": in.DiscountPct},
			})
		}
	}
	if in.MeterFeeTotal != 0 {
		cons(domain.InvoiceLine{Kind: "fixed_fee", Description: "Fixgebühr", Quantity: fp(float64(in.FeeMonths)), Unit: "Monat",
			UnitPrice: fp(in.MeterFee), UnitPriceUnit: "EUR", NetAmount: in.MeterFeeTotal})
	}
	if in.ParticipationFeeTotal != 0 {
		cons(domain.InvoiceLine{Kind: "participation_fee", Description: "Mitgliedsbeitrag", Quantity: fp(float64(in.FeeMonths)), Unit: "Monat",
			UnitPrice: fp(in.ParticipationFee), UnitPriceUnit: "EUR", NetAmount: in.ParticipationFeeTotal})
	}
	if in.ZpFeeTotal != 0 {
		cons(domain.InvoiceLine{Kind: "meter_point_fee", Description: "Zählpunktsgebühr", Quantity: fp(float64(in.ZpCount * in.FeeMonths)),
			Unit: "Zählpunkt-Monat", UnitPrice: fp(in.ZpFee), UnitPriceUnit: "EUR", NetAmount: in.ZpFeeTotal,
			Meta: map[string]any{"meter_points": in.ZpCount, "months": in.FeeMonths}})
	}
	for _, e := range in.ExtraMeters {
		cons(domain.InvoiceLine{Kind: "extra_meter", Description: e.Label, Quantity: fp(e.Kwh), Unit: "kWh",
			UnitPrice: fp(e.PriceCt), UnitPriceUnit: "ct/kWh", NetAmount: e.Amount})
	}
	if in.ServiceBezugTotal != 0 {
		cons(domain.InvoiceLine{Kind: "service_fee_consumption", Description: "Servicegebühr Bezug", Quantity: fp(in.ServiceBezugKwh), Unit: "kWh",
			UnitPrice: fp(in.ServiceBezugCtKwh), UnitPriceUnit: "ct/kWh", NetAmount: in.ServiceBezugTotal})
	}
	if in.ServiceEinspTotal != 0 { // auf Einspeise-kWh berechnet, aber gegen Bezug verbucht (EEG-USt)
		cons(domain.InvoiceLine{Kind: "service_fee_generation", Description: "Servicegebühr Einspeisung", Quantity: fp(in.ServiceEinspKwh), Unit: "kWh",
			UnitPrice: fp(in.ServiceEinspCtKwh), UnitPriceUnit: "ct/kWh", NetAmount: in.ServiceEinspTotal})
	}

	// Einspeisung (Gutschrift, negativ)
	if in.GenerationKwh > 0 || in.GenerationCredit != 0 {
		lines = append(lines, domain.InvoiceLine{
			Kind: "energy_generation", Side: "generation", Description: "Stromeinspeisung in die Gemeinschaft",
			Quantity: fp(in.GenerationKwh), Unit: "kWh", UnitPrice: fp(in.ProducerPriceCt), UnitPriceUnit: "ct/kWh",
			NetAmount: -in.GenerationCredit, VatPct: in.GenerationVatPct, VatAmount: -in.GenerationCredit * in.GenerationVatPct / 100,
			PeriodFrom: &in.PeriodStart, PeriodTo: &in.PeriodEnd,
		})
	}
	if in.Werbebonus != 0 {
		lines = append(lines, domain.InvoiceLine{Kind: "referral_bonus", Side: "other", Description: "Werbebonus",
			NetAmount: -in.Werbebonus}) // pauschal, USt-frei, nicht Teil der Steuerbemessung
	}
	return lines
}
