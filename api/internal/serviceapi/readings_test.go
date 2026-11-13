package serviceapi

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func day(y int, m time.Month, d int) *time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return &t
}

func testMPs() (consID, genID uuid.UUID, mps []domain.MeterPoint) {
	consID, genID = uuid.New(), uuid.New()
	mps = []domain.MeterPoint{
		{ID: consID, Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", RegistriertSeit: day(2026, 1, 1)},
		{ID: genID, Zaehlpunkt: zp2, Energierichtung: "GENERATION", RegistriertSeit: day(2026, 1, 1), AbgemeldetAm: day(2026, 3, 31)},
	}
	return
}

var now = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func TestProcessReadingsMapping(t *testing.T) {
	cons, gen, mps := testMPs()
	req := ReadingsRequest{Readings: []ReadingIn{
		{Zaehlpunkt: zp1, Zeitpunkt: "2026-02-01T00:00:00+01:00", GesamtKwh: f64(0.5), EigendeckungKwh: f64(0.3), GemeinschaftKwh: f64(0.1), Qualitaet: "L1"},
		{Zaehlpunkt: zp2, Zeitpunkt: "2026-02-01T00:15:00+01:00", GesamtKwh: f64(2), GemeinschaftKwh: f64(1.5), ReststromKwh: f64(0.5)},
	}}
	out, res := processReadings(req, buildWindows(mps), now)
	if res.Rejected.total() != 0 || len(out) != 2 {
		t.Fatalf("%+v", res)
	}
	c := out[0]
	if c.MeterPointID != cons || c.WhTotal != 0.5 || c.WhSelf != 0.3 || c.WhCommunity != 0.1 || c.Quality != "L1" || c.Source != "api" {
		t.Fatalf("consumption mapping: %+v", c)
	}
	g := out[1]
	if g.MeterPointID != gen || g.WhCommunity != 1.5 || g.WhSelf != 0.5 || g.Quality != "L0" {
		t.Fatalf("generation mapping: %+v", g)
	}
	if res.Period == nil || !res.Period.Bis.After(res.Period.Von) {
		t.Fatalf("period: %+v", res.Period)
	}
}

func TestProcessReadingsRejections(t *testing.T) {
	_, _, mps := testMPs()
	good := func() ReadingIn {
		return ReadingIn{Zaehlpunkt: zp1, Zeitpunkt: "2026-02-01T00:00:00+01:00", GesamtKwh: f64(1), EigendeckungKwh: f64(1)}
	}
	mod := func(f func(*ReadingIn)) ReadingIn { r := good(); f(&r); return r }
	cases := []struct {
		name string
		in   ReadingIn
		pick func(rejectCounts) int
	}{
		{"unknown zp", mod(func(r *ReadingIn) { r.Zaehlpunkt = "AT0010000000000000000000000000099" }), func(c rejectCounts) int { return c.UnknownZaehlpunkt }},
		{"before registration", mod(func(r *ReadingIn) { r.Zeitpunkt = "2025-12-31T23:45:00+01:00" }), func(c rejectCounts) int { return c.BeforeRegistration }},
		{"after deregistration", mod(func(r *ReadingIn) {
			r.Zaehlpunkt = zp2
			r.Zeitpunkt = "2026-04-01T00:00:00+02:00"
			r.EigendeckungKwh = nil
			r.GemeinschaftKwh = f64(1)
		}), func(c rejectCounts) int { return c.AfterDeregistration }},
		{"naive timestamp", mod(func(r *ReadingIn) { r.Zeitpunkt = "2026-02-01T00:00:00" }), func(c rejectCounts) int { return c.InvalidTimestamp }},
		{"unaligned", mod(func(r *ReadingIn) { r.Zeitpunkt = "2026-02-01T00:10:00+01:00" }), func(c rejectCounts) int { return c.InvalidTimestamp }},
		{"future", mod(func(r *ReadingIn) { r.Zeitpunkt = "2026-12-01T00:00:00+01:00" }), func(c rejectCounts) int { return c.InvalidTimestamp }},
		{"missing billing value", mod(func(r *ReadingIn) { r.EigendeckungKwh = nil }), func(c rejectCounts) int { return c.InvalidValue }},
		{"negative", mod(func(r *ReadingIn) { r.EigendeckungKwh = f64(-1) }), func(c rejectCounts) int { return c.InvalidValue }},
		{"implausible", mod(func(r *ReadingIn) { r.GesamtKwh = f64(1e9) }), func(c rejectCounts) int { return c.InvalidValue }},
		{"reststrom on consumption", mod(func(r *ReadingIn) { r.ReststromKwh = f64(1) }), func(c rejectCounts) int { return c.InvalidValue }},
		{"bad quality", mod(func(r *ReadingIn) { r.Qualitaet = "L9" }), func(c rejectCounts) int { return c.InvalidValue }},
	}
	for _, c := range cases {
		out, res := processReadings(ReadingsRequest{Readings: []ReadingIn{c.in}}, buildWindows(mps), now)
		if len(out) != 0 || c.pick(res.Rejected) != 1 || res.Rejected.total() != 1 || len(res.Examples) != 1 {
			t.Errorf("%s: out=%d rejected=%+v", c.name, len(out), res.Rejected)
		}
	}
}

func TestProcessReadingsDuplicateAndDeregistrationDay(t *testing.T) {
	_, _, mps := testMPs()
	a := ReadingIn{Zaehlpunkt: zp1, Zeitpunkt: "2026-02-01T00:00:00+01:00", GesamtKwh: f64(1), EigendeckungKwh: f64(1)}
	// gleicher Zeitpunkt in anderer Schreibweise (UTC) ist dasselbe Intervall
	b := ReadingIn{Zaehlpunkt: zp1, Zeitpunkt: "2026-01-31T23:00:00Z", GesamtKwh: f64(2), EigendeckungKwh: f64(2)}
	// letzter Tag der Teilnahme (abgemeldet_am inklusive) ist noch gültig
	last := ReadingIn{Zaehlpunkt: zp2, Zeitpunkt: "2026-03-31T23:45:00+02:00", GesamtKwh: f64(1), GemeinschaftKwh: f64(1)}
	out, res := processReadings(ReadingsRequest{Readings: []ReadingIn{a, b, last}}, buildWindows(mps), now)
	if len(out) != 2 || res.Rejected.Duplicate != 1 {
		t.Fatalf("out=%d %+v", len(out), res.Rejected)
	}
}

func TestResolveRecycledMeterPoint(t *testing.T) {
	oldID, newID := uuid.New(), uuid.New()
	mps := []domain.MeterPoint{
		{ID: oldID, Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", RegistriertSeit: day(2026, 1, 1), AbgemeldetAm: day(2026, 3, 31)},
		{ID: newID, Zaehlpunkt: zp1, Energierichtung: "CONSUMPTION", RegistriertSeit: day(2026, 4, 1)},
	}
	ws := buildWindows(mps)[zp1]
	at := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }
	if w, _ := resolve(ws, at("2026-03-31T23:45:00+02:00")); w == nil || w.id != oldID {
		t.Fatal("last slot of old member must stay with old row")
	}
	if w, _ := resolve(ws, at("2026-04-01T00:00:00+02:00")); w == nil || w.id != newID {
		t.Fatal("first slot of new member must go to new row")
	}
	if w, why := resolve(ws, at("2025-06-01T00:00:00+02:00")); w != nil || why != "before_registration" {
		t.Fatal(why)
	}
}

func TestParseSlotDSTAndOffsets(t *testing.T) {
	// 26.10.2026: zwei Mal 02:00–02:45 (CEST/CET) — beide Intervalle sind gültig und verschieden
	a, why1 := parseSlot("2026-10-25T02:00:00+02:00", now.AddDate(1, 0, 0))
	b, why2 := parseSlot("2026-10-25T02:00:00+01:00", now.AddDate(1, 0, 0))
	if why1 != "" || why2 != "" || !b.After(a) {
		t.Fatalf("%q %q %v %v", why1, why2, a, b)
	}
}

func TestToStoredGesamtOptional(t *testing.T) {
	v := 0.08
	total, community, self, _, problem := toStored(ReadingIn{EigendeckungKwh: &v}, "CONSUMPTION")
	if problem != "" || total != 0.08 || self != 0.08 || community != 0 {
		t.Fatalf("Bezug ohne gesamt: %v %v %v %q", total, community, self, problem)
	}
	total, community, _, _, problem = toStored(ReadingIn{GemeinschaftKwh: &v}, "GENERATION")
	if problem != "" || total != 0.08 || community != 0.08 {
		t.Fatalf("Einspeisung ohne gesamt: %v %v %q", total, community, problem)
	}
	g := 0.5
	total, _, _, _, _ = toStored(ReadingIn{GesamtKwh: &g, EigendeckungKwh: &v}, "CONSUMPTION")
	if total != 0.5 {
		t.Fatalf("explizites gesamt_kwh muss gelten, got %v", total)
	}
}
