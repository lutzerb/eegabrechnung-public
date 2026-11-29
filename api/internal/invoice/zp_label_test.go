package invoice

import (
	"strings"
	"testing"
)

// Tests use newPDF() (DejaVu, UTF-8) like the real invoices: the labels contain
// "…" and "–", which the built-in core fonts (e.g. Helvetica) cannot measure.

func TestWrapText_NeverCuts(t *testing.T) {
	pdf := newPDF()
	pdf.AddPage()
	pdf.SetFont("DejaVu", "", 7.5)

	short := "…1000009227526 – PV Dach Süd"
	if got := wrapText(pdf, short, 200); len(got) != 1 || got[0] != short {
		t.Errorf("text that fits must stay on one line unchanged, got %q", got)
	}

	long := "…1000009227526 – Photovoltaikanlage am Dach des Wirtschaftsgebäudes, Ostseite"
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
	pdf := newPDF()
	pdf.AddPage()
	pdf.SetFont("DejaVu", "", 7.5)
	mps := []MeterPointKwh{
		{Zaehlpunkt: "AT0010000000000000001000009227526"},
		{Zaehlpunkt: "AT0010000000000000001000015472461", Anlagenname: strings.Repeat("Sehr lange Anlagenbezeichnung ", 3)},
	}
	if h := mpLinesHeight(pdf, mps, 80, 30, 40, 4.5); h <= 2*4.5 {
		t.Errorf("long Anlagenname must add lines, height %.1f", h)
	}
}

func TestDrawMpLines_LongNameDoesNotPanic(t *testing.T) {
	pdf := newPDF()
	pdf.AddPage()
	pdf.SetFont("DejaVu", "", 7.5)
	mps := []MeterPointKwh{
		{Zaehlpunkt: "AT0010000000000000001000009227526", Anlagenname: "Haushalt", Kwh: 12.5},
		{Zaehlpunkt: "AT0010000000000000001000015472461", Anlagenname: strings.Repeat("Sehr lange Anlagenbezeichnung ", 3), Kwh: 7},
	}
	y0 := pdf.GetY()
	drawMpLines(pdf, mps, 80, 30, 40, 4.5)
	if got, want := pdf.GetY()-y0, mpLinesHeight(pdf, mps, 80, 30, 40, 4.5); got < want-0.01 || got > want+0.01 {
		t.Errorf("drawn height %.2f differs from estimate %.2f", got, want)
	}
	if err := pdf.Error(); err != nil {
		t.Fatalf("pdf error: %v", err)
	}
}
