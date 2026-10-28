package eda

import (
	"context"
	"fmt"
	"html"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/eda/types"
	"github.com/lutzerb/eegabrechnung/internal/eda/responsecodes"
	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
	invoicepkg "github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
)

// noticeGap is the minimum spacing between two operator mails from this process. On 2026-10-08
// three of eight error mails sent within the same second failed, most likely at the SMTP
// provider's per-second rate limit. Operator mails are rare, so spacing them costs nothing.
const noticeGap = 700 * time.Millisecond

var noticeThrottle struct {
	sync.Mutex
	last time.Time
}

// waitNoticeSlot blocks until at least noticeGap has passed since the previous operator mail.
func waitNoticeSlot() {
	noticeThrottle.Lock()
	defer noticeThrottle.Unlock()
	if d := noticeGap - time.Since(noticeThrottle.last); d > 0 {
		time.Sleep(d)
	}
	noticeThrottle.last = time.Now()
}

// operatorField is one row of the key/value table in an operator notice.
type operatorField struct {
	Label string
	Value string
}

// sendOperatorNotice e-mails the EEG operator — eeg.SMTPFrom, the same address all other EDA
// notices go to — about an inbound EDA message that needs a human. Every dynamic value is
// HTML-escaped. Runs synchronously; callers start it in a goroutine.
func (w *Worker) sendOperatorNotice(ctx context.Context, eeg *domain.EEG, emailType, subject, heading, intro string, fields []operatorField, advice string) {
	if eeg == nil {
		return
	}
	if eeg.SMTPHost == "" || eeg.SMTPFrom == "" {
		w.log.Warn("operator notice: no SMTP configured for EEG — skipping",
			"eeg_id", eeg.ID, "email_type", emailType, "subject", subject)
		return
	}
	if eeg.IsDemo {
		return
	}
	waitNoticeSlot()

	var rows strings.Builder
	for _, f := range fields {
		if strings.TrimSpace(f.Value) == "" {
			continue
		}
		fmt.Fprintf(&rows, `
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600; width: 40%%;">%s</td>
      <td style="padding: 6px 12px;">%s</td></tr>`, html.EscapeString(f.Label), html.EscapeString(f.Value))
	}
	adviceHTML := ""
	if advice != "" {
		adviceHTML = fmt.Sprintf(`<p style="margin-top: 16px;"><strong>Was zu tun ist:</strong> %s</p>`, html.EscapeString(advice))
	}
	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #b45309;">%s</h2>
<p>%s</p>
<table style="border-collapse: collapse; width: 100%%; font-size: 14px;">%s
</table>
%s
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Diese Nachricht wurde automatisch generiert (%s).</p>
</body>
</html>`, html.EscapeString(heading), html.EscapeString(intro), rows.String(), adviceHTML, html.EscapeString(eeg.DisplayNameOrName()))

	var msg strings.Builder
	msg.WriteString(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), eeg.SMTPFrom, subject))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(htmlBody)

	smtpCfg := invoicepkg.SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, smtpCfg, eeg.ID, emailType, eeg.SMTPFrom, subject, nil, nil, []byte(msg.String())); err != nil {
		w.log.Warn("operator notice email failed", "eeg_id", eeg.ID, "email_type", emailType, "error", err)
		return
	}
	w.log.Info("operator notice sent", "eeg_id", eeg.ID, "email_type", emailType, "subject", subject)
}

// notifyUnknownProcessAnswer tells the operator that a Netzbetreiber answer to one of our
// processes carried a MessageCode the worker does not handle. Before, such a message was
// only logged at info level and the process silently stayed where it was.
func (w *Worker) notifyUnknownProcessAnswer(ctx context.Context, proc *domain.EDAProcess, documentType, messageCode string, responseCodes []string) {
	eeg, err := w.eegRepo.GetByIDInternal(ctx, proc.EegID)
	if err != nil {
		w.log.Warn("unknown process answer: EEG not found", "eeg_id", proc.EegID, "error", err)
		return
	}
	subject := fmt.Sprintf("[EDA Hinweis] Unbekannte Rückmeldung %s zu %s für %s", messageCode, proc.ProcessType, proc.Zaehlpunkt)
	fields := []operatorField{
		{"Prozesstyp", proc.ProcessType},
		{"Zählpunkt", proc.Zaehlpunkt},
		{"Prozessstatus (unverändert)", proc.Status},
		{"Nachricht", documentType + " / " + messageCode},
		{"Antwortcodes", DescribeResponseCodes(responseCodes)},
		{"Prozess-ID", proc.ID.String()},
	}
	go w.sendOperatorNotice(context.WithoutCancel(ctx), eeg, "eda_unknown_message", subject,
		"Unbekannte EDA-Rückmeldung",
		"Der Netzbetreiber hat zu einem laufenden EDA-Prozess eine Rückmeldung geschickt, die das System nicht kennt. Der Prozess wurde deshalb nicht verändert.",
		fields,
		"Die Nachricht in der EDA-Verwaltung (Prozess bzw. Nachrichten) ansehen und den Prozess bei Bedarf von Hand nachziehen.")
}

// notifyUnhandledInbound tells the operator about an inbound message of a type the worker
// does not know at all. It is already stored in eda_errors; this makes it visible.
func (w *Worker) notifyUnhandledInbound(ctx context.Context, msg *types.Message) {
	eeg := w.resolveEEGForInbound(ctx, msg.GemeinschaftID, msg.To)
	if eeg == nil {
		w.log.Warn("unhandled inbound message: no EEG resolvable for notice",
			"process", msg.Process, "message_id", msg.ID, "to", msg.To)
		return
	}
	subject := fmt.Sprintf("[EDA Hinweis] Unbekannter EDA-Nachrichtentyp %q", msg.Process)
	fields := []operatorField{
		{"Nachrichtentyp", msg.Process},
		{"Absender", msg.From},
		{"Betreff", msg.Subject},
		{"Zählpunkt(e)", extractZaehlpunkte(msg.XMLPayload)},
		{"Message-ID", msg.ID},
	}
	go w.sendOperatorNotice(context.WithoutCancel(ctx), eeg, "eda_unknown_message", subject,
		"Unbekannter EDA-Nachrichtentyp",
		"Es ist eine EDA-Nachricht eingegangen, die das System nicht verarbeiten kann. Sie wurde gespeichert, aber nicht ausgewertet.",
		fields,
		"Die Nachricht in der EDA-Verwaltung unter Fehler ansehen und klären, ob daraus etwas zu tun ist.")
}

// notifyUnmatchedRevoke tells the operator about a CMRevoke (Aufhebung) that matches neither
// one of our processes nor an active Zählpunkt with the same ConsentId. Before, it was only
// logged — the Zählpunkt then silently stopped delivering data.
func (w *Worker) notifyUnmatchedRevoke(ctx context.Context, result *edaxml.CMRevokeDoc, storedConsentID string) {
	eeg := w.resolveEEGForInbound(ctx, "", result.To)
	if eeg == nil {
		w.log.Warn("unmatched CMRevoke: no EEG resolvable for notice",
			"to", result.To, "metering_point", result.MeteringPoint)
		return
	}
	subject := fmt.Sprintf("[EDA Hinweis] Aufhebung für Zählpunkt %s ohne passende Anmeldung", result.MeteringPoint)
	fields := []operatorField{
		{"Zählpunkt", result.MeteringPoint},
		{"Nachricht", result.MessageCode},
		{"Zustimmungs-ID laut Netzbetreiber", result.ConsentID},
		{"Zustimmungs-ID im System", storedConsentID},
		{"Ende der Zustimmung (Rohwert)", result.ConsentEnd},
		{"Grund laut Netzbetreiber", result.ReasonText()},
	}
	go w.sendOperatorNotice(context.WithoutCancel(ctx), eeg, "eda_unsolicited_revoke", subject,
		"Aufhebung ohne passende Anmeldung",
		"Der Netzbetreiber hat eine Zustimmung aufgehoben, die das System keinem aktiven Zählpunkt zuordnen konnte. Es wurde nichts geändert.",
		fields,
		"Prüfen, ob der Zählpunkt zur Gemeinschaft gehört. Wenn ja, das Abmeldedatum in der Zählpunkt-Bearbeitung von Hand setzen und mit dem Mitglied klären, wie es weitergeht.")
}

// resolveEEGForInbound finds the EEG an inbound message belongs to, by Gemeinschafts-ID or
// by the receiving Marktpartner-ID. Returns nil if neither matches.
func (w *Worker) resolveEEGForInbound(ctx context.Context, gemeinschaftID, receiver string) *domain.EEG {
	if gemeinschaftID != "" {
		if eeg, err := w.eegRepo.GetByGemeinschaftID(ctx, gemeinschaftID); err == nil {
			return eeg
		}
	}
	receiver = strings.TrimSpace(receiver)
	if receiver == "" {
		return nil
	}
	eegs, err := w.eegRepo.ListEEGsWithIMAPCredentials(ctx)
	if err != nil {
		return nil
	}
	for _, eeg := range eegs {
		if strings.EqualFold(eeg.EdaMarktpartnerID, receiver) {
			return eeg
		}
	}
	return nil
}

// revokeAdvice explains, per ReasonKey, what the operator has to do after the Netzbetreiber
// ended a participation. ReasonKey 2 is the case that went unnoticed in October 2026: the
// member's meter no longer provides quarter-hour values, which only the member can fix.
func revokeAdvice(result *edaxml.CMRevokeDoc, isIMP bool) string {
	if !isIMP {
		return "Das Mitglied hat die Datenfreigabe für die Energiegemeinschaft beim Netzbetreiber zurückgezogen. Mit dem Mitglied klären, ob es austreten möchte oder die Freigabe versehentlich entzogen hat; im zweiten Fall den Zählpunkt über eine neue Online-Anmeldung wieder anmelden."
	}
	switch result.ReasonKey {
	case 1:
		return "Das Mitglied ist laut Netzbetreiber nicht mehr Vertragspartner für diesen Zählpunkt (z. B. Umzug, Mieter- oder Eigentümerwechsel). Klären, ob ein Austritt vorliegt oder ein neuer Vertragspartner beitreten soll."
	case 2:
		return "Für diesen Zähler stehen beim Netzbetreiber keine Viertelstundenwerte (mehr) zur Verfügung. Das Mitglied bitten, die Viertelstundenmessung beim Netzbetreiber zu aktivieren (die Registrierung im Smart-Meter-Portal allein reicht nicht), danach den Zählpunkt über eine neue Online-Anmeldung wieder anmelden."
	case 3:
		return "Für den Zählpunkt ist ein neuer Flexibilitätsdienstleister eingetragen. Mit dem Mitglied klären, wie es weitergeht."
	}
	return "Den Grund prüfen. War die Abmeldung ungewollt, den Zählpunkt über eine neue Online-Anmeldung wieder anmelden."
}

// sendRevokeNotice informs the operator that the Netzbetreiber ended a Zählpunkt's
// participation without a CM_REV_SP from us (unsolicited CMRevoke) — sent for both the
// Netzbetreiber-initiated (IMP/CCMI) and the customer-initiated (CCMS) variant, and also when
// the end date could not be read (abgemeldetAm == nil), in which case nothing was deregistered.
func (w *Worker) sendRevokeNotice(ctx context.Context, mp *domain.MeterPoint, eeg *domain.EEG, result *edaxml.CMRevokeDoc, isIMP bool, abgemeldetAm *time.Time, closedRegistrations int) {
	memberName := "(unbekannt)"
	if member, mErr := w.memberRepo.GetByID(ctx, mp.MemberID); mErr == nil {
		memberName = member.Name1
		if member.Name2 != "" {
			memberName = member.Name2 + " " + member.Name1
		}
	}

	heading := "Zählpunkt vom Netzbetreiber ausgetragen"
	subject := fmt.Sprintf("[EDA Hinweis] Zählpunkt %s (%s) vom Netzbetreiber ausgetragen", mp.Zaehlpunkt, memberName)
	intro := fmt.Sprintf("Der Netzbetreiber hat die Teilnahme dieses Zählpunkts an der Energiegemeinschaft %s von sich aus beendet — nicht auf unsere Veranlassung.", eeg.DisplayNameOrName())
	if !isIMP {
		heading = "Zustimmung beim Netzbetreiber widerrufen"
		subject = fmt.Sprintf("[EDA Hinweis] Zählpunkt %s (%s): Zustimmung beim Netzbetreiber widerrufen", mp.Zaehlpunkt, memberName)
		intro = fmt.Sprintf("Für diesen Zählpunkt wurde die Zustimmung zur Teilnahme an der Energiegemeinschaft %s beim Netzbetreiber widerrufen.", eeg.DisplayNameOrName())
	}

	nbEnd := result.ConsentEnd
	if end, ok := result.ConsentEndDate(); ok {
		nbEnd = end.Format("02.01.2006")
	}
	systemState := "NICHT abgemeldet — das Ende-Datum fehlte oder war nicht lesbar. Bitte „Abgemeldet am“ in der Zählpunkt-Bearbeitung von Hand setzen."
	if abgemeldetAm != nil {
		systemState = "abgemeldet zum " + abgemeldetAm.Format("02.01.2006")
		if closedRegistrations > 0 {
			systemState += "; die offene Anmeldung wurde abgeschlossen, eine Neuanmeldung ist möglich"
		}
	}

	codeDetail := fmt.Sprintf("%s, ReasonKey %d", result.MessageCode, result.ReasonKey)
	if result.Reason != "" && result.Reason != result.ReasonText() {
		codeDetail += fmt.Sprintf(", Rohtext %q", result.Reason)
	}

	fields := []operatorField{
		{"Mitglied", memberName},
		{"Zählpunkt", mp.Zaehlpunkt},
		{"Energierichtung", mp.Energierichtung},
		{"Grund laut Netzbetreiber", result.ReasonText()},
		{"Ende laut Netzbetreiber", nbEnd},
		{"Im System", systemState},
		{"Nachricht", codeDetail},
	}
	w.sendOperatorNotice(ctx, eeg, "eda_unsolicited_revoke", subject, heading, intro, fields, revokeAdvice(result, isIMP))
}

// effectiveRevokeEnd turns the Netzbetreiber's ConsentEnd into the date stored as
// abgemeldet_am. Wiener Netze answer a revoke right after the start of a participation with
// an end *before* the start (ConsentEnd 30.09., registriert_seit 01.10.); a registration period
// that ends before it begins is useless for the history and for billing, so it is closed on
// its first day instead.
func effectiveRevokeEnd(consentEnd time.Time, registriertSeit *time.Time) time.Time {
	end := consentEnd.UTC().Truncate(24 * time.Hour)
	if registriertSeit != nil {
		start := registriertSeit.UTC().Truncate(24 * time.Hour)
		if end.Before(start) {
			return start
		}
	}
	return end
}

// linkMessageToProcess attaches a stored inbound message to a process (best effort).
func (w *Worker) linkMessageToProcess(ctx context.Context, msgID, procID uuid.UUID) {
	if msgID == uuid.Nil || procID == uuid.Nil {
		return
	}
	if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, procID); err != nil {
		w.log.Warn("failed to set eda_process_id", "id", msgID, "process_id", procID, "error", err)
	}
}

// DescribeResponseCodes renders codes as "203 – Zustimmung wurde entzogen; 99 – …" using the
// shared table in package responsecodes. Unknown codes are listed with their number only.
func DescribeResponseCodes(codes []string) string {
	parts := make([]string, 0, len(codes))
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if txt, ok := responsecodes.Codes[c]; ok {
			parts = append(parts, fmt.Sprintf("%s – %s", c, txt))
		} else {
			parts = append(parts, c+" – (unbekannter Code)")
		}
	}
	return strings.Join(parts, "; ")
}

// ResponseCodesFromErrMsg extracts the ResponseCodes from an error_msg such as
// "ABBRUCH_ECON response_codes=[203]" (shared parser in package responsecodes).
func ResponseCodesFromErrMsg(errMsg string) []string {
	var out []string
	for _, c := range responsecodes.Parse(errMsg) {
		out = append(out, c.Code)
	}
	return out
}
