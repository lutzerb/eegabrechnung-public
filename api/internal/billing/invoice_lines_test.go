package billing

import (
	"math"
	"testing"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/invoice"
)

func sumNet(in []float64) float64 {
	var s float64
	for _, v := range in {
		s += v
	}
	return s
}

func TestBuildInvoiceLinesSumsToInvoice(t *testing.T) {
	// Prosument: Bezug 100 kWh (10 frei, 10 % Rabatt → 81 kWh à 12 ct), Fixgebühr 2×2,5, Zählpunkte 2×2 Monate à 1 €,
	// Servicegebühren, Einspeisung 50 kWh à 7 ct, Werbebonus 5 €
	energyNet := 81 * 12.0 / 100
	serviceB, serviceE := 100*0.5/100, 50*0.2/100
	in := lineInput{
		EffectiveConsumptionKwh: 81, GrossConsumptionKwh: 100, FreeKwh: 10, DiscountPct: 10, EnergyOnlyNet: energyNet, EnergyPriceCt: 12,
		MeterFee: 2.5, MeterFeeTotal: 5, FeeMonths: 2, ZpFee: 1, ZpCount: 2, ZpFeeTotal: 4,
		ServiceBezugKwh: 100, ServiceBezugCtKwh: 0.5, ServiceBezugTotal: serviceB,
		ServiceEinspKwh: 50, ServiceEinspCtKwh: 0.2, ServiceEinspTotal: serviceE,
		GenerationKwh: 50, GenerationCredit: 50 * 7.0 / 100, ProducerPriceCt: 7,
		ConsumptionVatPct: 20, GenerationVatPct: 0, Werbebonus: 5,
		PeriodStart: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), PeriodEnd: time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC),
	}
	lines := buildInvoiceLines(in)
	consumptionNet := energyNet + 5 + 4 + serviceB + serviceE
	wantNet := consumptionNet - in.GenerationCredit - in.Werbebonus
	var nets []float64
	var consVat float64
	kinds := map[string]bool{}
	for _, l := range lines {
		nets = append(nets, l.NetAmount)
		kinds[l.Kind] = true
		if l.Side == "consumption" {
			consVat += l.VatAmount
		}
	}
	if math.Abs(sumNet(nets)-wantNet) > 1e-9 {
		t.Fatalf("sum of lines %.6f != invoice net %.6f", sumNet(nets), wantNet)
	}
	if math.Abs(consVat-consumptionNet*0.2) > 1e-9 {
		t.Fatalf("consumption VAT %.6f != %.6f", consVat, consumptionNet*0.2)
	}
	for _, k := range []string{"energy_consumption", "fixed_fee", "meter_point_fee", "service_fee_consumption", "service_fee_generation", "energy_generation", "referral_bonus"} {
		if !kinds[k] {
			t.Errorf("missing line kind %s", k)
		}
	}
	if kinds["participation_fee"] {
		t.Error("zero participation fee must not produce a line")
	}
	// Gutschrift-Zeilen negativ, Bonus ohne USt
	for _, l := range lines {
		if (l.Kind == "energy_generation" || l.Kind == "referral_bonus") && l.NetAmount >= 0 {
			t.Errorf("%s must be negative", l.Kind)
		}
		if l.Kind == "referral_bonus" && (l.VatPct != 0 || l.VatAmount != 0) {
			t.Error("bonus must be VAT free")
		}
	}
}

func TestBuildInvoiceLinesMonthlyBreakdown(t *testing.T) {
	jan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	m := []invoice.MonthlyKwh{
		{Month: jan, ConsumptionKwh: 40, EnergyPriceCt: 10},
		{Month: feb, ConsumptionKwh: 60, EnergyPriceCt: 12},
	}
	in := lineInput{EffectiveConsumptionKwh: 100, GrossConsumptionKwh: 100, EnergyOnlyNet: 40*0.10 + 60*0.12, EnergyPriceCt: 11.2, Monthly: m}
	lines := buildInvoiceLines(in)
	if len(lines) != 2 || lines[0].Meta["month"] != "2026-01" || math.Abs(lines[0].NetAmount+lines[1].NetAmount-in.EnergyOnlyNet) > 1e-9 {
		t.Fatalf("%+v", lines)
	}
}

func TestBuildInvoiceLinesPureProducerCreditNote(t *testing.T) {
	lines := buildInvoiceLines(lineInput{GenerationKwh: 200, GenerationCredit: 14, ProducerPriceCt: 7, GenerationVatPct: 13})
	if len(lines) != 1 || lines[0].NetAmount != -14 || lines[0].VatAmount != -14*0.13 || lines[0].Side != "generation" {
		t.Fatalf("%+v", lines)
	}
}
