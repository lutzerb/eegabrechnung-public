package invoice

import (
	"strings"
	"testing"

	"github.com/go-pdf/fpdf"
)

func TestWrapText_NeverCuts(t *testing.T) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.AddPage()
	pdf.SetFont("Helvetica", "", 8)

	short := "...1000009227526 - PV Dach"
	if got := wrapText(pdf, short, 200); len(got) != 1 || got[0] != short {
		t.Errorf("text that fits must stay on one line unchanged, got %q", got)
	}

	long := "...1000009227526 - Photovoltaikanlage am Dach des Wirtschaftsgebaeudes, Ostseite"
	lines := wrapText(pdf, long, 50)
	if len(lines) < 2 {
		t.Fatalf("long label should wrap, got %q", lines)
	}
	for _, l := range lines {
		if w := pdf.GetStringWidth(l); w > 50.01 {
			t.Errorf("line %q is %.1fmm wide, max 50", l, w)
		}
	}
	// Every word of the original must still be there (nothing cut off).
	joined := strings.Join(lines, " ")
	for _, word := range strings.Fields(long) {
		if !strings.Contains(joined, word) {
			t.Errorf("word %q lost while wrapping: %q", word, lines)
		}
	}
}

func TestMpLinesHeight(t *testing.T) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.AddPage()
	pdf.SetFont("Helvetica", "", 8)
	mps := []MeterPointKwh{
		{Zaehlpunkt: "AT0010000000000000001000009227526"},
		{Zaehlpunkt: "AT0010000000000000001000015472461", Anlagenname: strings.Repeat("Sehr lange Anlagenbezeichnung ", 3)},
	}
	if h := mpLinesHeight(pdf, mps, 80, 30, 40, 4.5); h <= 2*4.5 {
		t.Errorf("long Anlagenname must add lines, height %.1f", h)
	}
}
