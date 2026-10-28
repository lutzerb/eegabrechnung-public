package handler

// „Bisher offener Betrag" im Mitgliederportal (Mindestbetrag je Rechnung).
//
// Die Gemeinschaft rechnet ein Mitglied erst ab, wenn sein Bruttosaldo seit der
// letzten Rechnung den Mindestbetrag der EEG (eegs.min_invoice_amount_eur) erreicht —
// über alle Monate seit der letzten Rechnung, bei Prosumern Bezug und Einspeisung
// saldiert. Dieser Endpunkt rechnet den Saldo seit der letzten Rechnung mit genau der
// Logik der Abrechnung (Preview-Lauf nur für dieses Mitglied, ohne PDF), damit die
// Zahl im Portal mit der späteren Rechnung übereinstimmt.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/billing"
)

// SetBillingService gibt dem Portal-Handler Zugriff auf die Abrechnung. Setter statt
// Konstruktor-Parameter, damit der Konstruktor-Aufruf in main.go unverändert bleibt.
func (h *MemberPortalHandler) SetBillingService(s *billing.Service) {
	if s != nil {
		h.billingSvc = s
	}
}

// openBalanceBiller ist der Ausschnitt von *billing.Service, den der Endpunkt braucht.
// Als Interface hier, damit member_portal.go keinen neuen Import braucht.
type openBalanceBiller interface {
	RunBilling(ctx context.Context, eegID uuid.UUID, opts billing.RunOptions) (*billing.RunResult, error)
}

type openBalanceResponse struct {
	// Enabled ist false, wenn die EEG keinen Mindestbetrag gesetzt hat — das Portal
	// zeigt dann nichts an.
	Enabled      bool    `json:"enabled"`
	ThresholdEur float64 `json:"threshold_eur"`
	// HasData ist false, solange seit der letzten Rechnung keine abrechenbaren
	// Messwerte (L0–L2) eingetroffen sind.
	HasData bool `json:"has_data"`
	// Zeitraum in Wiener Kalendertagen (YYYY-MM-DD). PeriodEnd ist der Datenstand.
	PeriodStart string `json:"period_start,omitempty"`
	PeriodEnd   string `json:"period_end,omitempty"`
	// AmountEur ist der Bruttosaldo: positiv = das Mitglied zahlt, negativ = Guthaben.
	AmountEur        float64 `json:"amount_eur"`
	ConsumptionKwh   float64 `json:"consumption_kwh"`
	GenerationKwh    float64 `json:"generation_kwh"`
	ThresholdReached bool    `json:"threshold_reached"`
	// LastInvoiceEnd ist das Ende des zuletzt abgerechneten Zeitraums, leer ohne Rechnung.
	LastInvoiceEnd string `json:"last_invoice_end,omitempty"`

	// Austritt. Nach dem Austritt wird sofort schlussabgerechnet,
	// unabhängig vom Mindestbetrag.
	// ExitDate ist das Austrittsdatum (YYYY-MM-DD), leer ohne Austritt.
	ExitDate string `json:"exit_date,omitempty"`
	// FinalSettlement: Austritt eingetragen oder Mitglied inaktiv — der offene Betrag
	// kommt mit der Schlussabrechnung, die Schwelle spielt keine Rolle mehr.
	FinalSettlement bool `json:"final_settlement"`
	// FullySettled: FinalSettlement und nichts mehr offen — abgerechnet bis zum
	// Austrittsdatum (bzw. inaktiv ohne Datum, dann wird ohnehin nicht mehr abgerechnet).
	FullySettled bool `json:"fully_settled"`
}

// openBalanceWindow bestimmt den offenen Zeitraum in Wiener Kalendertagen:
//   - Beginn: der Tag nach dem letzten abgerechneten period_end; ohne Rechnung der
//     Tag des ersten Messwerts (die Abrechnung klemmt zusätzlich auf das Beitrittsdatum).
//   - Ende: der letzte vollständig gelieferte Tag (23:59:59). Ein angebrochener Tag
//     zählt noch nicht — sonst wäre der Betrag bis zur Nachlieferung zu niedrig.
//
// lastBilledEnd ist ein DATE (pgx: Mitternacht UTC), die Messwerte sind Zeitpunkte.
// ok ist false, wenn es keine Daten gibt oder seit der letzten Rechnung noch kein
// vollständiger Tag geliefert wurde.
func openBalanceWindow(lastBilledEnd, firstReading, lastReading *time.Time, loc *time.Location) (start, end time.Time, ok bool) {
	if lastReading == nil {
		return time.Time{}, time.Time{}, false
	}
	switch {
	case lastBilledEnd != nil:
		d := lastBilledEnd.UTC()
		start = time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc)
	case firstReading != nil:
		f := firstReading.In(loc)
		start = time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, loc)
	default:
		return time.Time{}, time.Time{}, false
	}
	// Der letzte Viertelstundenwert eines vollständigen Tages D endet um 24:00 —
	// gleich, ob ts den Beginn (23:45) oder das Ende (00:00 von D+1) des Intervalls
	// markiert, landet ts+15min im Tag D+1 bzw. darin. Der Tag davor ist vollständig.
	l := lastReading.Add(15 * time.Minute).In(loc)
	end = time.Date(l.Year(), l.Month(), l.Day()-1, 23, 59, 59, 0, loc)
	if !start.Before(end) {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

// GetOpenBalance handles GET /api/v1/public/portal/open-balance
//
//	@Summary		Bisher offener Betrag seit der letzten Rechnung
//	@Description	Bruttosaldo des Mitglieds seit der letzten Rechnung bis zum letzten vollständig gelieferten Tag, gerechnet wie die Abrechnung. enabled=false, wenn die EEG keinen Mindestbetrag gesetzt hat.
//	@Tags			Mitgliederportal
//	@Produce		json
//	@Param			X-Portal-Session	header		string	true	"Portal session token"
//	@Success		200					{object}	openBalanceResponse
//	@Failure		401					{object}	map[string]string
//	@Failure		500					{object}	map[string]string
//	@Router			/public/portal/open-balance [get]
func (h *MemberPortalHandler) GetOpenBalance(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	resp, err := h.computeOpenBalance(r.Context(), memberID, eegID)
	if err != nil {
		jsonError(w, "calculation error", http.StatusInternalServerError)
		return
	}
	writeOpenBalance(w, resp)
}

// computeOpenBalance rechnet den offenen Betrag eines Mitglieds. Gemeinsamer Kern für
// das Portal und weitere Aufrufer (z. B. eine Mitglieder-App). Fehler sind bereits
// geloggt.
func (h *MemberPortalHandler) computeOpenBalance(ctx context.Context, memberID, eegID uuid.UUID) (openBalanceResponse, error) {
	resp, err := h.computeOpenBalanceRaw(ctx, memberID, eegID)
	if err != nil {
		return openBalanceResponse{}, err
	}
	resp.FullySettled = fullySettled(resp)
	return resp, nil
}

// fullySettled: ausgetreten bzw. inaktiv, nichts mehr offen und — bei
// eingetragenem Austrittsdatum — bis mindestens zu diesem Tag abgerechnet. Ohne die
// Datumsprüfung hieße has_data=false nach dem Austritt auch „Netzbetreiber hat noch
// nicht geliefert", und das Portal würde fälschlich „vollständig abgerechnet" zeigen.
// Datumsvergleich als Text, beide im Format YYYY-MM-DD.
func fullySettled(r openBalanceResponse) bool {
	if !r.Enabled || !r.FinalSettlement || r.HasData {
		return false
	}
	if r.ExitDate == "" {
		return true // inaktiv ohne Austrittsdatum: wird nicht mehr abgerechnet
	}
	return r.LastInvoiceEnd != "" && r.LastInvoiceEnd >= r.ExitDate
}

func (h *MemberPortalHandler) computeOpenBalanceRaw(ctx context.Context, memberID, eegID uuid.UUID) (openBalanceResponse, error) {
	threshold, err := h.eegRepo.GetMinInvoiceAmountEur(ctx, eegID)
	if err != nil {
		slog.Error("open balance: threshold", "error", err, "eeg_id", eegID)
		return openBalanceResponse{}, err
	}
	resp := openBalanceResponse{Enabled: threshold > 0 && h.billingSvc != nil, ThresholdEur: threshold}
	if !resp.Enabled {
		return resp, nil
	}

	lastBilled, err := h.invoiceRepo.LastBilledPeriodEnd(ctx, eegID, memberID)
	if err != nil {
		slog.Error("open balance: last invoice", "error", err, "member_id", memberID)
		return openBalanceResponse{}, err
	}
	if lastBilled != nil {
		resp.LastInvoiceEnd = lastBilled.UTC().Format("2006-01-02")
	}

	// Austritt. Die Status-Felder werden am Ende aus has_data abgeleitet.
	member, err := h.memberRepo.GetByID(ctx, memberID)
	if err != nil || member == nil {
		slog.Error("open balance: member", "error", err, "member_id", memberID)
		return openBalanceResponse{}, errors.New("member not found")
	}
	resp.FinalSettlement = member.Status == "INACTIVE" || member.AustrittsDatum != nil
	if member.AustrittsDatum != nil {
		resp.ExitDate = member.AustrittsDatum.UTC().Format("2006-01-02")
	}
	first, last, err := h.readingRepo.MemberDataWindow(ctx, eegID, memberID)
	if err != nil {
		slog.Error("open balance: data window", "error", err, "member_id", memberID)
		return openBalanceResponse{}, err
	}

	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		loc = time.UTC
	}
	start, end, ok := openBalanceWindow(lastBilled, first, last, loc)
	if !ok {
		return resp, nil
	}

	result, err := h.billingSvc.RunBilling(ctx, eegID, billing.RunOptions{
		PeriodStart: start,
		PeriodEnd:   end,
		MemberIDs:   []uuid.UUID{memberID},
		Preview:     true,
		SkipPDF:     true,
	})
	if errors.Is(err, billing.ErrNoReadings) {
		return resp, nil
	}
	if err != nil {
		slog.Error("open balance: preview", "error", err, "member_id", memberID)
		return openBalanceResponse{}, err
	}

	var found bool
	for _, inv := range result.Invoices {
		if inv.MemberID != memberID {
			continue
		}
		found = true
		resp.AmountEur += inv.TotalAmount
		resp.ConsumptionKwh += inv.ConsumptionKwh
		resp.GenerationKwh += inv.GenerationKwh
		// Die Abrechnung klemmt auf Beitritt/Austritt — den tatsächlichen Zeitraum zeigen.
		resp.PeriodStart = inv.PeriodStart.In(loc).Format("2006-01-02")
		resp.PeriodEnd = inv.PeriodEnd.In(loc).Format("2006-01-02")
	}
	if !found {
		// Mitglied im Zeitraum nicht abrechenbar (z. B. ausgetreten) — nichts offen.
		return resp, nil
	}
	resp.HasData = true
	resp.AmountEur = math.Round(resp.AmountEur*100) / 100
	resp.ThresholdReached = math.Abs(resp.AmountEur) >= threshold
	return resp, nil
}

func writeOpenBalance(w http.ResponseWriter, resp openBalanceResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}
