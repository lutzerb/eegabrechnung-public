package repository

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func TestDedupReadings_LastWinsFirstOrderKept(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(15 * time.Minute)
	in := []domain.EnergyReading{
		{MeterPointID: a, Ts: t0, WhTotal: 1},
		{MeterPointID: b, Ts: t0, WhTotal: 2},
		{MeterPointID: a, Ts: t1, WhTotal: 3},
		{MeterPointID: a, Ts: t0, WhTotal: 4}, // duplicate of the first → replaces it
	}
	got := dedupReadings(in)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	want := []float64{4, 2, 3}
	for i, w := range want {
		if got[i].WhTotal != w {
			t.Errorf("got[%d].WhTotal = %v, want %v", i, got[i].WhTotal, w)
		}
	}
	if got := dedupReadings(nil); len(got) != 0 {
		t.Errorf("nil input: got %d rows", len(got))
	}
}
