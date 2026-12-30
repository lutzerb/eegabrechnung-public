package handler

import (
	"strings"
	"testing"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func strp(s string) *string { return &s }

func baseConfirmReq() *domain.OnboardingRequest {
	return &domain.OnboardingRequest{
		Name1: "Max", Name2: "Muster", Phone: "",
		Strasse: "Hauptstraße 1", PLZ: "2700", Ort: "Wiener Neustadt",
		IBAN: "AT611904300234573201", BIC: "",
		MeterPoints: []domain.OnboardingMeterPoint{
			{Zaehlpunkt: "AT0020000000000000000000020110583", Direction: "CONSUMPTION", ParticipationFactor: 60},
			{Zaehlpunkt: "AT0020000000000000000000100401335", Direction: "GENERATION", GenerationType: "PV"},
		},
	}
}

func TestApplyConfirmEditsNoChange(t *testing.T) {
	out, changes, msg := applyConfirmEdits(baseConfirmReq(), confirmEditRequest{})
	if msg != "" || len(changes) != 0 {
		t.Fatalf("expected no change, got msg=%q changes=%v", msg, changes)
	}
	if out.IBAN != "AT611904300234573201" || out.Strasse != "Hauptstraße 1" {
		t.Fatalf("values must stay unchanged: %+v", out)
	}
}

func TestApplyConfirmEditsSameValuesAreNoChange(t *testing.T) {
	_, changes, msg := applyConfirmEdits(baseConfirmReq(), confirmEditRequest{
		Name1: strp("Max"), Strasse: strp("  Hauptstraße 1 "), IBAN: strp("AT611904300234573201"),
	})
	if msg != "" || len(changes) != 0 {
		t.Fatalf("identical values must not count as a change: msg=%q changes=%v", msg, changes)
	}
}

func TestApplyConfirmEditsChanges(t *testing.T) {
	out, changes, msg := applyConfirmEdits(baseConfirmReq(), confirmEditRequest{
		Strasse: strp("Neue Gasse 5"), Phone: strp("0664 1234567"), IBAN: strp("DE89370400440532013000"),
	})
	if msg != "" {
		t.Fatalf("unexpected validation message: %q", msg)
	}
	if out.Strasse != "Neue Gasse 5" || out.Phone != "0664 1234567" || out.IBAN != "DE89370400440532013000" {
		t.Fatalf("values not applied: %+v", out)
	}
	joined := strings.Join(changes, "|")
	for _, want := range []string{"Straße (alt: Hauptstraße 1)", "Telefon (alt: leer)", "IBAN (alt: …3201)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, joined)
		}
	}
	if strings.Contains(joined, "AT611904300234573201") {
		t.Errorf("old IBAN must not appear in full: %q", joined)
	}
}

func TestApplyConfirmEditsValidation(t *testing.T) {
	cases := map[string]confirmEditRequest{
		"invalid IBAN":   {IBAN: strp("AT00INVALID")},
		"empty name":     {Name1: strp("   ")},
		"empty street":   {Strasse: strp("")},
		"too long field": {Ort: strp(strings.Repeat("x", 200))},
	}
	for name, in := range cases {
		if _, _, msg := applyConfirmEdits(baseConfirmReq(), in); msg == "" {
			t.Errorf("%s: expected a validation message", name)
		}
	}
}

func TestApplyConfirmEditsMeterPoints(t *testing.T) {
	out, changes, msg := applyConfirmEdits(baseConfirmReq(), confirmEditRequest{
		MeterPoints: &[]confirmMeterPointEdit{
			{Zaehlpunkt: "at 0020000000000000000000020110999", Direction: "CONSUMPTION"},
			{Zaehlpunkt: "AT0020000000000000000000100401335", Direction: "CONSUMPTION"},
		},
	})
	if msg != "" {
		t.Fatalf("unexpected validation message: %q", msg)
	}
	if out.MeterPoints[0].Zaehlpunkt != "AT0020000000000000000000020110999" {
		t.Errorf("number must be normalised (spaces removed, upper case): %q", out.MeterPoints[0].Zaehlpunkt)
	}
	if out.MeterPoints[0].ParticipationFactor != 60 {
		t.Errorf("other fields of a meter point must stay: %+v", out.MeterPoints[0])
	}
	if out.MeterPoints[1].Direction != "CONSUMPTION" || out.MeterPoints[1].GenerationType != "" {
		t.Errorf("direction change must drop the generation type: %+v", out.MeterPoints[1])
	}
	joined := strings.Join(changes, "|")
	for _, want := range []string{"Zählpunkt 1 (alt: AT0020000000000000000000020110583)", "Richtung Zählpunkt 2 (alt: Einspeisung)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, joined)
		}
	}
}

func TestApplyConfirmEditsMeterPointsUnchanged(t *testing.T) {
	_, changes, msg := applyConfirmEdits(baseConfirmReq(), confirmEditRequest{
		MeterPoints: &[]confirmMeterPointEdit{
			{Zaehlpunkt: "AT0020000000000000000000020110583", Direction: "CONSUMPTION"},
			{Zaehlpunkt: "AT0020000000000000000000100401335", Direction: "GENERATION"},
		},
	})
	if msg != "" || len(changes) != 0 {
		t.Fatalf("identical meter points must not count as a change: msg=%q changes=%v", msg, changes)
	}
}

func TestApplyConfirmEditsMeterPointValidation(t *testing.T) {
	ok1 := confirmMeterPointEdit{Zaehlpunkt: "AT0020000000000000000000020110583", Direction: "CONSUMPTION"}
	ok2 := confirmMeterPointEdit{Zaehlpunkt: "AT0020000000000000000000100401335", Direction: "GENERATION"}
	cases := map[string][]confirmMeterPointEdit{
		"fewer meter points": {ok1},
		"more meter points":  {ok1, ok2, ok2},
		"too short":          {ok1, {Zaehlpunkt: "AT0020", Direction: "GENERATION"}},
		"not Austrian":       {ok1, {Zaehlpunkt: "DE0020000000000000000000100401335", Direction: "GENERATION"}},
		"duplicate":          {ok1, ok1},
		"invalid direction":  {ok1, {Zaehlpunkt: ok2.Zaehlpunkt, Direction: "BOTH"}},
	}
	for name, mps := range cases {
		in := confirmEditRequest{MeterPoints: &mps}
		if _, _, msg := applyConfirmEdits(baseConfirmReq(), in); msg == "" {
			t.Errorf("%s: expected a validation message", name)
		}
	}
}
