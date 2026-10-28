package billing

import (
	"strings"
	"testing"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func gapFor(zp, member string, lastReading, alertSent *time.Time) repository.MeterPointGap {
	g := repository.MeterPointGap{MemberName: member, LastReadingAt: lastReading}
	g.MeterPoint = domain.MeterPoint{Zaehlpunkt: zp, GapAlertSentAt: alertSent}
	return g
}

func TestSplitGaps_NewVersusReminderOldestFirst(t *testing.T) {
	d := func(day int) *time.Time { t := time.Date(2026, 10, day, 21, 45, 0, 0, time.UTC); return &t }
	gaps := []repository.MeterPointGap{
		gapFor("ZP-NEW-RECENT", "A", d(15), nil),
		gapFor("ZP-OPEN", "B", d(1), d(7)),
		gapFor("ZP-NEW-OLD", "C", d(1), nil),
		gapFor("ZP-NEW-NEVER", "D", nil, nil),
	}
	newGaps, openGaps := splitGaps(gaps)
	var order []string
	for _, g := range newGaps {
		order = append(order, g.Zaehlpunkt)
	}
	if strings.Join(order, ",") != "ZP-NEW-NEVER,ZP-NEW-OLD,ZP-NEW-RECENT" {
		t.Errorf("new gaps order = %v", order)
	}
	if len(openGaps) != 1 || openGaps[0].Zaehlpunkt != "ZP-OPEN" {
		t.Errorf("open gaps = %+v", openGaps)
	}
}

func TestBuildGapEmail(t *testing.T) {
	now := time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)
	last := time.Date(2026, 10, 1, 21, 45, 0, 0, time.UTC)
	sent := time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC)
	newGaps := []repository.MeterPointGap{gapFor("ZP-1", "Max <Muster>", &last, nil)}
	openGaps := []repository.MeterPointGap{gapFor("ZP-2", "Erika Muster", &last, &sent)}

	subject, body := buildGapEmail("EEG Test", 5, newGaps, openGaps, now)
	if subject != "[Datenlücke] 1 neu, 1 weiterhin offen: Zählpunkte ohne Daten — EEG Test" {
		t.Errorf("subject = %q", subject)
	}
	for _, want := range []string{"Neu ohne Daten (1)", "Weiterhin ohne Daten (Erinnerung) (1)", "Max &lt;Muster&gt;", "01.10.2026 (vor 18 Tag(en))", "alle 7 Tage"} {
		if !strings.Contains(body, want) {
			t.Errorf("body misses %q", want)
		}
	}

	subjectOnlyOpen, bodyOnlyOpen := buildGapEmail("EEG Test", 5, nil, openGaps, now)
	if subjectOnlyOpen != "[Datenlücke] 1 weiterhin offen: Zählpunkte ohne Daten — EEG Test" {
		t.Errorf("subject (only open) = %q", subjectOnlyOpen)
	}
	if strings.Contains(bodyOnlyOpen, "Neu ohne Daten") {
		t.Error("empty section should be omitted")
	}
}
