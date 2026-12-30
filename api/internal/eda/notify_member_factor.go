package eda

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/eda/responsecodes"
	invoicepkg "github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
)

// sendFactorChangeFailedToMember tells the member that a Teilnahmefaktor-Änderung
// (EC_PRTFACT_CHG) was not carried out because the Netzbetreiber rejected it or the
// request could not be processed. Until now only the EEG operator was mailed
// (sendEDAErrorNotification); the member just saw the factor staying unchanged.
//
// Runs synchronously (callers already run in a goroutine). Idempotent via
// eda_processes.customer_notified_at (unused for this process type otherwise).
// Silently skipped for demo EEGs, members without email and EEGs without SMTP.
func (w *Worker) sendFactorChangeFailedToMember(ctx context.Context, proc *domain.EDAProcess, eeg *domain.EEG) {
	if proc == nil {
		return
	}
	w.sendFactorChangeFailedMail(ctx, []*domain.EDAProcess{proc}, eeg)
}

// ResendFactorChangeFailedEmails sends the "Änderung nicht durchgeführt" mail for already
// failed EC_PRTFACT_CHG processes (operator recovery, e.g. for failures that happened
// before the member mail existed). Processes of the same member are combined into ONE mail.
// Processes already notified are skipped.
func (w *Worker) ResendFactorChangeFailedEmails(ctx context.Context, processIDs []uuid.UUID) []error {
	var errs []error
	type group struct {
		eegID uuid.UUID
		procs []*domain.EDAProcess
	}
	groups := map[uuid.UUID]*group{} // by member ID
	var order []uuid.UUID
	for _, id := range processIDs {
		proc, err := w.edaProcRepo.GetByID(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("process %s not found: %w", id, err))
			continue
		}
		if proc.MeterPointID == nil || *proc.MeterPointID == uuid.Nil {
			errs = append(errs, fmt.Errorf("process %s has no meter_point_id", id))
			continue
		}
		mp, err := w.meterPointRepo.GetByID(ctx, *proc.MeterPointID)
		if err != nil {
			errs = append(errs, fmt.Errorf("meter point for process %s not found: %w", id, err))
			continue
		}
		g, ok := groups[mp.MemberID]
		if !ok {
			g = &group{eegID: proc.EegID}
			groups[mp.MemberID] = g
			order = append(order, mp.MemberID)
		}
		g.procs = append(g.procs, proc)
	}
	for _, memberID := range order {
		g := groups[memberID]
		eeg, err := w.eegRepo.GetByIDInternal(ctx, g.eegID)
		if err != nil {
			errs = append(errs, fmt.Errorf("EEG %s not found: %w", g.eegID, err))
			continue
		}
		if !w.sendFactorChangeFailedMail(ctx, g.procs, eeg) {
			errs = append(errs, fmt.Errorf("member %s: mail not sent (see log)", memberID))
		}
	}
	return errs
}

// sendFactorChangeFailedMail sends one mail covering all given failed EC_PRTFACT_CHG
// processes; they must belong to the same member and EEG. Returns true if a mail was sent.
func (w *Worker) sendFactorChangeFailedMail(ctx context.Context, procs []*domain.EDAProcess, eeg *domain.EEG) bool {
	if eeg == nil || eeg.IsDemo || eeg.SMTPHost == "" || eeg.SMTPFrom == "" {
		return false
	}
	var todo []*domain.EDAProcess
	for _, proc := range procs {
		if proc.ProcessType != "EC_PRTFACT_CHG" || (proc.Status != "error" && proc.Status != "rejected") {
			continue
		}
		if proc.MeterPointID == nil || *proc.MeterPointID == uuid.Nil {
			continue
		}
		// Re-check idempotency against the stored row — the passed-in proc may be stale.
		if fresh, err := w.edaProcRepo.GetByID(ctx, proc.ID); err == nil && fresh.CustomerNotifiedAt != nil {
			continue
		}
		todo = append(todo, proc)
	}
	if len(todo) == 0 {
		return false
	}
	mp, err := w.meterPointRepo.GetByID(ctx, *todo[0].MeterPointID)
	if err != nil {
		w.log.Warn("factor change failed email: meter point not found", "meter_point_id", *todo[0].MeterPointID, "error", err)
		return false
	}
	member, err := w.memberRepo.GetByID(ctx, mp.MemberID)
	if err != nil || member.Email == "" {
		w.log.Warn("factor change failed email: member not found or no email", "member_id", mp.MemberID, "error", err)
		return false
	}

	memberName := member.FullName()
	eegName := eeg.DisplayNameOrName()

	var zpItems strings.Builder
	var reasons []string
	seenReason := map[string]bool{}
	has188 := false
	has189 := false
	hasCodes := false
	for _, proc := range todo {
		requested := ""
		if proc.ParticipationFactor != nil {
			requested = fmt.Sprintf(" – gewünschter Teilnahmefaktor: %s %%", formatFactor(*proc.ParticipationFactor))
		}
		fmt.Fprintf(&zpItems, "<li><code>%s</code>%s</li>", html.EscapeString(proc.Zaehlpunkt), html.EscapeString(requested))
		for _, c := range responsecodes.Parse(proc.ErrorMsg) {
			hasCodes = true
			if c.Code == "188" {
				has188 = true
			}
			if c.Code == "189" {
				has189 = true
			}
			if !seenReason[c.Label] {
				seenReason[c.Label] = true
				reasons = append(reasons, c.Label)
			}
		}
	}

	reasonHTML := `<p>Die Anfrage konnte technisch nicht an den Netzbetreiber übermittelt bzw. von diesem nicht verarbeitet werden.</p>`
	if hasCodes {
		var items strings.Builder
		for _, r := range reasons {
			fmt.Fprintf(&items, "<li>%s</li>", html.EscapeString(r))
		}
		reasonHTML = fmt.Sprintf(`<p>Begründung des Netzbetreibers:</p><ul>%s</ul>`, items.String())
	}
	adviceHTML := `<p>Wenn Sie die Änderung weiterhin wünschen, wenden Sie sich bitte an die Energiegemeinschaft.</p>`
	if has189 { // Zählpunkt in dieser Gemeinschaft (noch) nicht angemeldet
		adviceHTML = `<p><strong>Was Sie tun können:</strong> Eine Änderung des Teilnahmefaktors ist erst möglich, wenn Ihr Zählpunkt bei dieser Energiegemeinschaft angemeldet ist. Ihre Anmeldung wurde bisher nicht abgeschlossen. Bitte schließen Sie zuerst die Anmeldung ab (falls Sie dazu eine E-Mail mit einem Link zur erneuten Anmeldung erhalten haben, können Sie dort auch den gewünschten Teilnahmefaktor angeben) oder wenden Sie sich an die Energiegemeinschaft.</p>`
	} else if has188 { // Summe der Teilnahmefaktoren > 100 %
		adviceHTML = `<p><strong>Was Sie tun können:</strong> Die Summe Ihrer Teilnahmefaktoren in allen Energiegemeinschaften, an denen Sie mit diesem Zählpunkt teilnehmen, darf 100&nbsp;% nicht übersteigen. Bitte stellen Sie im Mitgliederportal (Tab „Zählpunkte“) einen neuen Antrag mit einem entsprechend niedrigeren Wert.</p>`
	}

	intro := "die Änderung des Teilnahmefaktors für den folgenden Zählpunkt"
	if len(todo) > 1 {
		intro = "die Änderung des Teilnahmefaktors für die folgenden Zählpunkte"
	}
	subject := fmt.Sprintf("Ihre Änderung des Teilnahmefaktors bei %s konnte nicht durchgeführt werden", eegName)
	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #b45309;">Teilnahmefaktor nicht geändert</h2>
<p>Liebe(r) %s,</p>
<p>%s bei der Energiegemeinschaft <strong>%s</strong> konnte <strong>nicht durchgeführt werden</strong>:</p>
<ul>%s</ul>
%s
<p><strong>Ihr bisheriger Teilnahmefaktor bleibt unverändert aufrecht.</strong></p>
%s
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Diese Nachricht wurde automatisch generiert (%s).</p>
</body>
</html>`,
		html.EscapeString(memberName), intro, html.EscapeString(eegName), zpItems.String(),
		reasonHTML, adviceHTML, html.EscapeString(eegName))

	var msg strings.Builder
	msg.WriteString(mailutil.Headers(mailutil.FormatAddress(eegName, eeg.SMTPFrom), member.Email, subject))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(htmlBody)

	memID := member.ID
	smtpCfg := invoicepkg.SMTPConfigFromEEG(eeg)
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, smtpCfg, eeg.ID, "eda_factor_change_failed", member.Email, subject, &memID, nil, []byte(msg.String())); err != nil {
		w.log.Warn("factor change failed email failed", "member_id", member.ID, "error", err)
		return false
	}
	w.log.Info("factor change failed email sent to member", "member_id", member.ID, "processes", len(todo))
	for _, proc := range todo {
		if err := w.edaProcRepo.SetCustomerNotified(ctx, proc.ID); err != nil {
			w.log.Warn("failed to set customer_notified_at", "process_id", proc.ID, "error", err)
		}
	}
	return true
}

// formatFactor renders 75 as "75" and 12.5 as "12,5".
func formatFactor(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return strings.Replace(s, ".", ",", 1)
}
