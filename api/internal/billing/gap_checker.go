package billing

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// gapReminderDays is how often a still-open gap is reported again. Until October 2026 every
// gap was reported exactly once; that single mail arrived the night after a large batch of
// delivery delays around the EDA changeover and was read as one more delay.
const gapReminderDays = 7

// GapChecker runs hourly and detects registered meter points without recent energy readings.
type GapChecker struct {
	eegRepo        *repository.EEGRepository
	meterPointRepo *repository.MeterPointRepository
	emailLogRepo   *repository.EmailLogRepository
	log            *slog.Logger
}

// NewGapChecker creates a new GapChecker.
func NewGapChecker(eegRepo *repository.EEGRepository, meterPointRepo *repository.MeterPointRepository, emailLogRepo *repository.EmailLogRepository) *GapChecker {
	return &GapChecker{
		eegRepo:        eegRepo,
		meterPointRepo: meterPointRepo,
		emailLogRepo:   emailLogRepo,
		log:            slog.Default().With("component", "gap-checker"),
	}
}

// Run starts the hourly gap-check loop. Call this in a goroutine; it runs until ctx is cancelled.
func (g *GapChecker) Run(ctx context.Context) {
	for {
		// Fire at the next whole hour
		now := time.Now()
		next := now.Truncate(time.Hour).Add(time.Hour)
		delay := time.Until(next)
		g.log.Info("gap-checker: next check", "at", next.Format("2006-01-02 15:04 MST"), "in", delay.Round(time.Minute))

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			g.runChecks(ctx)
		}
	}
}

func (g *GapChecker) runChecks(ctx context.Context) {
	eegs, err := g.eegRepo.ListGapAlertEEGs(ctx)
	if err != nil {
		g.log.Error("gap-checker: failed to list EEGs", "error", err)
		return
	}
	for _, eeg := range eegs {
		g.checkEEG(ctx, eeg)
	}
}

func (g *GapChecker) checkEEG(ctx context.Context, eeg *domain.EEG) {
	log := g.log.With("eeg_id", eeg.ID, "eeg_name", eeg.Name)

	threshold := eeg.GapAlertThresholdDays
	if threshold <= 0 {
		threshold = 5
	}

	// 1a. Clear alerts for meter points that are no longer eligible (member inactive, abgemeldet, etc.).
	if err := g.meterPointRepo.ClearGapAlertForInactivePoints(ctx, eeg.ID); err != nil {
		log.Error("gap-checker: failed to clear inactive alerts", "error", err)
	}

	// 1b. Reset alerts for meter points that now have recent readings.
	if err := g.meterPointRepo.ResetGapAlertIfReadingsRecent(ctx, eeg.ID, threshold); err != nil {
		log.Error("gap-checker: failed to reset stale alerts", "error", err)
	}

	// 2. Find meter points with a new gap, or a known gap whose last alert is older than
	//    gapReminderDays.
	gaps, err := g.meterPointRepo.GetMeterPointsWithGap(ctx, eeg.ID, threshold, gapReminderDays)
	if err != nil {
		log.Error("gap-checker: failed to query gaps", "error", err)
		return
	}
	if len(gaps) == 0 {
		return
	}
	newGaps, openGaps := splitGaps(gaps)

	log.Warn("gap-checker: gap(s) detected", "new", len(newGaps), "still_open", len(openGaps))

	// 3. Send email notification (if SMTP configured and not demo).
	if !eeg.IsDemo {
		g.sendGapEmail(ctx, eeg, threshold, newGaps, openGaps)
	}

	// 4. Mark each meter point so we don't spam.
	for _, gap := range gaps {
		if err := g.meterPointRepo.SetGapAlertSent(ctx, gap.ID); err != nil {
			log.Error("gap-checker: failed to set gap_alert_sent_at", "meter_point_id", gap.ID, "error", err)
		}
	}
}

// splitGaps separates gaps reported for the first time (no gap_alert_sent_at yet) from
// reminders, each sorted by the oldest last reading first so long gaps stand out.
func splitGaps(gaps []repository.MeterPointGap) (newGaps, openGaps []repository.MeterPointGap) {
	for _, gap := range gaps {
		if gap.GapAlertSentAt == nil {
			newGaps = append(newGaps, gap)
		} else {
			openGaps = append(openGaps, gap)
		}
	}
	byOldestReading := func(list []repository.MeterPointGap) {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i].LastReadingAt, list[j].LastReadingAt
			if a == nil || b == nil {
				return a == nil && b != nil
			}
			return a.Before(*b)
		})
	}
	byOldestReading(newGaps)
	byOldestReading(openGaps)
	return newGaps, openGaps
}

func (g *GapChecker) sendGapEmail(ctx context.Context, eeg *domain.EEG, threshold int, newGaps, openGaps []repository.MeterPointGap) {
	if eeg.SMTPHost == "" || eeg.SMTPFrom == "" {
		g.log.Warn("gap-checker: no SMTP configured — skipping email", "eeg_id", eeg.ID)
		return
	}
	subject, body := buildGapEmail(eeg.DisplayNameOrName(), threshold, newGaps, openGaps, time.Now())
	g.sendHTMLEmail(ctx, eeg, "gap_alert", subject, body)
}

// buildGapEmail renders the gap alert. New gaps and still-open gaps are separate tables, and the
// text says how to tell a delivery delay (many Zählpunkte at once) from a problem at a single
// Zählpunkt — the distinction that was missing when a revoked participation went unnoticed.
func buildGapEmail(eegName string, threshold int, newGaps, openGaps []repository.MeterPointGap, now time.Time) (string, string) {
	var subjectParts []string
	if len(newGaps) > 0 {
		subjectParts = append(subjectParts, fmt.Sprintf("%d neu", len(newGaps)))
	}
	if len(openGaps) > 0 {
		subjectParts = append(subjectParts, fmt.Sprintf("%d weiterhin offen", len(openGaps)))
	}
	subject := fmt.Sprintf("[Datenlücke] %s: Zählpunkte ohne Daten — %s", strings.Join(subjectParts, ", "), eegName)

	table := func(title string, gaps []repository.MeterPointGap) string {
		if len(gaps) == 0 {
			return ""
		}
		var rows strings.Builder
		for _, gap := range gaps {
			lastStr := "noch nie Daten"
			if gap.LastReadingAt != nil {
				daysSince := now.Sub(*gap.LastReadingAt).Hours() / 24
				lastStr = fmt.Sprintf("%s (vor %.0f Tag(en))", gap.LastReadingAt.Format("02.01.2006"), daysSince)
			}
			fmt.Fprintf(&rows, `
  <tr>
    <td style="padding:6px 12px; border-bottom:1px solid #e2e8f0; font-family:monospace; font-size:12px;">%s</td>
    <td style="padding:6px 12px; border-bottom:1px solid #e2e8f0; font-size:13px;">%s</td>
    <td style="padding:6px 12px; border-bottom:1px solid #e2e8f0; font-size:13px; color:#dc2626;">%s</td>
  </tr>`, html.EscapeString(gap.Zaehlpunkt), html.EscapeString(gap.MemberName), lastStr)
		}
		return fmt.Sprintf(`
<h3 style="margin-top: 20px; font-size: 15px;">%s (%d)</h3>
<table style="border-collapse: collapse; width: 100%%; font-size: 13px;">
  <thead>
    <tr style="background:#f1f5f9;">
      <th style="text-align:left; padding:8px 12px; font-size:12px; font-weight:600; color:#475569;">Zählpunkt</th>
      <th style="text-align:left; padding:8px 12px; font-size:12px; font-weight:600; color:#475569;">Mitglied</th>
      <th style="text-align:left; padding:8px 12px; font-size:12px; font-weight:600; color:#475569;">Letzte Daten</th>
    </tr>
  </thead>
  <tbody>%s</tbody>
</table>`, title, len(gaps), rows.String())
	}

	body := fmt.Sprintf(`<!DOCTYPE html>
<html><head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 650px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #ea580c;">Datenlücken-Alarm: fehlende Energiedaten</h2>
<p>Bei der Energiegemeinschaft <strong>%s</strong> liefern Zählpunkte seit mehr als
   <strong>%d Tagen</strong> keine Energiedaten.</p>
%s%s
<p style="margin-top:24px;">
  <strong>Einordnung:</strong> Fehlen Daten bei sehr vielen Zählpunkten gleichzeitig, liegt meist eine
  Lieferverzögerung des Netzbetreibers vor. Einzelne Zählpunkte mit einer langen oder weiterhin offenen
  Lücke deuten dagegen auf ein Problem am Zählpunkt hin — etwa eine Aufhebung durch den Netzbetreiber,
  fehlende Viertelstundenwerte oder einen Zählertausch. Diese bitte in der EDA-Verwaltung prüfen
  (Prozesse und Nachrichten des Zählpunkts).
</p>
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">
  Diese Benachrichtigung wurde automatisch generiert. Weiterhin offene Lücken werden alle %d Tage
  erneut gemeldet, bis wieder aktuelle Daten vorhanden sind.
</p>
</body></html>`,
		html.EscapeString(eegName), threshold,
		table("Neu ohne Daten", newGaps),
		table("Weiterhin ohne Daten (Erinnerung)", openGaps),
		gapReminderDays)
	return subject, body
}

func (g *GapChecker) sendHTMLEmail(ctx context.Context, eeg *domain.EEG, emailType, subject, htmlBody string) {
	var msg strings.Builder
	msg.WriteString(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), eeg.SMTPFrom, subject))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(htmlBody)

	cfg := invoice.SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}
	if err := invoice.SendLogged(ctx, g.emailLogRepo, cfg, eeg.ID, emailType, eeg.SMTPFrom, subject, nil, nil, []byte(msg.String())); err != nil {
		g.log.Warn("gap-checker: email send failed", "eeg_id", eeg.ID, "error", err)
	}
}
