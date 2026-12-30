package eda

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	invoicepkg "github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
)

// hasResponseCode reports whether codes contains the given Netzbetreiber response code.
func hasResponseCode(codes []string, code string) bool {
	for _, c := range codes {
		if strings.TrimSpace(c) == code {
			return true
		}
	}
	return false
}

// sendParticipationExceededMail tells the member that the Netzbetreiber rejected the
// registration with code 188 (Teilnahmefaktor würde 100 % überschreiten), explains how
// the Teilnahmefaktor works and offers a one-time link that re-submits the registration
// once the member has adjusted the factors in their other communities. Every new
// rejection with 188 sends the mail again (with a new link).
// Idempotent per process via customer_notified_at.
func (w *Worker) sendParticipationExceededMail(ctx context.Context, proc *domain.EDAProcess, eeg *domain.EEG) bool {
	if proc == nil || eeg == nil || eeg.IsDemo || eeg.SMTPHost == "" || eeg.SMTPFrom == "" ||
		proc.ProcessType != "EC_REQ_ONL" || proc.MeterPointID == nil || *proc.MeterPointID == uuid.Nil {
		return false
	}
	codes := proc.ResponseCodes
	if fresh, err := w.edaProcRepo.GetByID(ctx, proc.ID); err == nil {
		if fresh.CustomerNotifiedAt != nil {
			return false
		}
		codes = fresh.ResponseCodes
	}
	// Code 184 "Kunde hat optiert" (Smart-Meter-Opt-out) braucht eine andere Anleitung als 188.
	optOut := hasResponseCode(codes, "184") && !hasResponseCode(codes, "188")
	mp, err := w.meterPointRepo.GetByID(ctx, *proc.MeterPointID)
	if err != nil {
		w.log.Warn("participation exceeded mail: meter point not found", "error", err)
		return false
	}
	member, err := w.memberRepo.GetByID(ctx, mp.MemberID)
	if err != nil || member.Email == "" {
		w.log.Warn("participation exceeded mail: member not found or no email", "member_id", mp.MemberID, "error", err)
		return false
	}
	attempt := w.edaProcRepo.RetryAttempt(ctx, proc.ID)

	link := ""
	if eeg.PortalBaseURL != "" {
		token, err := w.edaProcRepo.IssueRetryToken(ctx, proc.ID)
		if err != nil {
			w.log.Warn("participation exceeded mail: token failed", "error", err)
			return false
		}
		link = fmt.Sprintf("%s/portal/anmeldung-erneuern?token=%s", strings.TrimRight(eeg.PortalBaseURL, "/"), token)
	}

	eegName := eeg.DisplayNameOrName()

	buttonLabel, buttonNote := "Ich habe meine Anpassungen durchgeführt – erneut anmelden",
		"Sie gelangen auf eine Seite, auf der Sie die erneute Anmeldung bestätigen und den Teilnahmefaktor prüfen können. Erst dann wird sie an den Netzbetreiber übermittelt. Der Link kann einmal verwendet werden."
	buttonHTML := `<p>Bitte wenden Sie sich an die Energiegemeinschaft, sobald Sie Ihre Teilnahmefaktoren angepasst haben.</p>`
	if optOut {
		buttonLabel, buttonNote = "Ich habe das Opt-out aufheben lassen – erneut anmelden",
			"Sie gelangen auf eine Seite, auf der Sie die erneute Anmeldung bestätigen können. Erst dann wird sie an den Netzbetreiber übermittelt. Der Link kann einmal verwendet werden."
		buttonHTML = `<p>Bitte wenden Sie sich an die Energiegemeinschaft, sobald das Opt-out aufgehoben wurde.</p>`
	}
	if link != "" {
		buttonHTML = fmt.Sprintf(`<p style="text-align:center; margin: 28px 0;"><a href="%s" style="background:#1e40af; color:#ffffff; padding:12px 24px; border-radius:8px; text-decoration:none; font-weight:bold;">%s</a></p>
<p style="color:#64748b; font-size:13px;">%s</p>`, html.EscapeString(link), buttonLabel, buttonNote)
	}

	factor := ""
	if proc.ParticipationFactor != nil {
		factor = fmt.Sprintf(" (gewünschter Teilnahmefaktor: %s&nbsp;%%)", formatFactor(*proc.ParticipationFactor))
	}
	headline := "Ihre Anmeldung konnte nicht abgeschlossen werden"
	what := "Ihre Anmeldung"
	if attempt > 0 {
		headline = "Die erneute Anmeldung war leider wieder nicht erfolgreich"
		what = "Ihre erneute Anmeldung"
	}
	lead := fmt.Sprintf(`der Netzbetreiber hat %s für den Zählpunkt <strong><code>%s</code></strong>%s bei der Energiegemeinschaft <strong>%s</strong> <strong>abgelehnt</strong>, weil der <strong>Teilnahmefaktor von 100&nbsp;%% überschritten</strong> würde.`,
		what, html.EscapeString(proc.Zaehlpunkt), factor, html.EscapeString(eegName))

	needed := "mindestens 1&nbsp;% (die Summe aller Faktoren darf 100&nbsp;% nicht übersteigen)"
	if proc.ParticipationFactor != nil {
		needed = fmt.Sprintf("der gewünschte Anteil von <strong>%s&nbsp;%%</strong> (mindestens aber 1&nbsp;%%)", formatFactor(*proc.ParticipationFactor))
	}

	example := "(sodass die Summe aller Faktoren höchstens 100&nbsp;% beträgt)"
	if f := proc.ParticipationFactor; f != nil {
		if *f < 100 {
			example = fmt.Sprintf("(bei einem gewünschten Faktor von %s&nbsp;%% dort auf höchstens <strong>%s&nbsp;%%</strong>)", formatFactor(*f), formatFactor(100-*f))
		} else {
			example = "(bei einem gewünschten Faktor von 100&nbsp;% müsste der Zählpunkt dort ganz abgemeldet werden – oder Sie wählen auf der nächsten Seite einen kleineren Faktor)"
		}
	}

	subject := fmt.Sprintf("Anmeldung bei %s: Teilnahmefaktor muss angepasst werden", eegName)
	if attempt > 0 {
		subject = fmt.Sprintf("Anmeldung bei %s: weiterhin Teilnahmefaktor überschritten", eegName)
	}
	emailType := "eda_participation_exceeded"
	var htmlBody string
	if optOut {
		emailType = "eda_opt_out"
		subject = fmt.Sprintf("Anmeldung bei %s: Smart-Meter-Opt-out muss aufgehoben werden", eegName)
		if attempt > 0 {
			subject = fmt.Sprintf("Anmeldung bei %s: weiterhin Smart-Meter-Opt-out hinterlegt", eegName)
		}
		htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #b45309;">%s</h2>
<p>Liebe(r) %s,</p>
<p>der Netzbetreiber hat %s für den Zählpunkt <strong><code>%s</code></strong> bei der Energiegemeinschaft <strong>%s</strong> <strong>abgelehnt</strong>, weil für diesen Zähler ein <strong>Opt-out</strong> hinterlegt ist („Kunde hat optiert“).</p>
<h3>Was bedeutet das?</h3>
<p>Sie haben bei Ihrem Netzbetreiber festgelegt, dass Ihr digitaler Stromzähler (Smart Meter) mit eingeschränktem Funktionsumfang betrieben wird. Dabei werden keine Viertelstundenwerte ausgelesen. Für die Teilnahme an einer Energiegemeinschaft sind Viertelstundenwerte aber notwendig, weil nur damit berechnet werden kann, wie viel Energie gemeinsam erzeugt und verbraucht wurde.</p>
<h3>Was Sie tun müssen</h3>
<ol>
<li>Wenden Sie sich an Ihren <strong>Netzbetreiber</strong> (Kundenportal, Service-Hotline oder Formular auf dessen Website) und lassen Sie das Opt-out für den oben genannten Zählpunkt <strong>aufheben</strong> („Opt-in“, Auslesen der Viertelstundenwerte). Nennen Sie dabei Ihre Zählpunktnummer.</li>
<li>Warten Sie auf die Bestätigung des Netzbetreibers. Das kann einige Tage dauern.</li>
<li>Klicken Sie danach auf den Knopf unten. Wir melden Sie dann erneut an.</li>
</ol>
%s
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Bei Fragen wenden Sie sich bitte an die Energiegemeinschaft <strong>%s</strong>. Diese Nachricht wurde automatisch generiert.</p>
</body>
</html>`, headline, html.EscapeString(member.FullName()), what, html.EscapeString(proc.Zaehlpunkt), html.EscapeString(eegName), buttonHTML, html.EscapeString(eegName))
	} else {
		htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #b45309;">%s</h2>
<p>Liebe(r) %s,</p>
<p>%s</p>
<h3>Was ist der Teilnahmefaktor?</h3>
<p>Der Teilnahmefaktor legt fest, mit welchem Anteil (in Prozent) ein Zählpunkt an einer Energiegemeinschaft teilnimmt. Ein Zählpunkt darf an mehreren Energiegemeinschaften gleichzeitig teilnehmen, die <strong>Summe aller Teilnahmefaktoren darf aber höchstens 100&nbsp;%%</strong> betragen. Der kleinstmögliche Teilnahmefaktor je Gemeinschaft ist <strong>1&nbsp;%%</strong>, es muss also mindestens dieser Anteil frei sein. Nimmt Ihr Zählpunkt bereits bei einer anderen Gemeinschaft mit 100&nbsp;%% teil, ist für eine weitere kein Anteil mehr frei.</p>
<h3>Was Sie tun müssen</h3>
<ol>
<li>Verringern Sie den Teilnahmefaktor dieses Zählpunkts bei Ihrer <strong>bisherigen Energiegemeinschaft</strong> %s, sodass für die neue Gemeinschaft %s frei bleibt. Das geht üblicherweise über das Mitgliederportal bzw. die Verwaltung der bisherigen Gemeinschaft.</li>
<li>Warten Sie, bis die Änderung beim Netzbetreiber wirksam ist (meist ab dem nächsten Tag).</li>
<li>Klicken Sie danach auf den Knopf unten. Dort können Sie den Teilnahmefaktor für die neue Anmeldung bei Bedarf ändern (z.&nbsp;B. niedriger als ursprünglich angefragt). Wir melden Sie dann automatisch erneut an.</li>
</ol>
%s
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Bei Fragen wenden Sie sich bitte an die Energiegemeinschaft <strong>%s</strong>. Diese Nachricht wurde automatisch generiert.</p>
</body>
</html>`, headline, html.EscapeString(member.FullName()), lead, example, needed, buttonHTML, html.EscapeString(eegName))
	}

	var msg strings.Builder
	msg.WriteString(mailutil.Headers(mailutil.FormatAddress(eegName, eeg.SMTPFrom), member.Email, subject))
	msg.WriteString("MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n")
	msg.WriteString(htmlBody)

	memID := member.ID
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, invoicepkg.SMTPConfigFromEEG(eeg), eeg.ID,
		emailType, member.Email, subject, &memID, nil, []byte(msg.String())); err != nil {
		w.log.Warn("participation exceeded mail failed", "member_id", member.ID, "error", err)
		return false
	}
	w.log.Info("participation exceeded mail sent", "member_id", member.ID, "zaehlpunkt", proc.Zaehlpunkt, "attempt", attempt)
	if err := w.edaProcRepo.SetCustomerNotified(ctx, proc.ID); err != nil {
		w.log.Warn("failed to set customer_notified_at", "process_id", proc.ID, "error", err)
	}
	return true
}

// ResendParticipationExceededEmails sends the mail for already rejected registrations
// (code 188) that were rejected before the automatic mail existed. Skips processes that
// are not a rejected EC_REQ_ONL with code 188 or were already notified.
func (w *Worker) ResendParticipationExceededEmails(ctx context.Context, processIDs []uuid.UUID) []error {
	var errs []error
	for _, id := range processIDs {
		proc, err := w.edaProcRepo.GetByID(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("process %s not found: %w", id, err))
			continue
		}
		if proc.ProcessType != "EC_REQ_ONL" || proc.Status != "rejected" || !(hasResponseCode(proc.ResponseCodes, "188") || hasResponseCode(proc.ResponseCodes, "184")) {
			errs = append(errs, fmt.Errorf("process %s is not a rejected registration with code 188 or 184", id))
			continue
		}
		eeg, err := w.eegRepo.GetByIDInternal(ctx, proc.EegID)
		if err != nil {
			errs = append(errs, fmt.Errorf("EEG for process %s not found: %w", id, err))
			continue
		}
		if !w.sendParticipationExceededMail(ctx, proc, eeg) {
			errs = append(errs, fmt.Errorf("process %s: mail not sent (already notified or see log)", id))
		}
	}
	return errs
}
