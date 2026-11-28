package handler

import "testing"

func TestLimitRunes(t *testing.T) {
	if got := limitRunes("PV Dach Süd", 60); got != "PV Dach Süd" {
		t.Errorf("short text changed: %q", got)
	}
	if got := limitRunes("Wärmepumpe Süd", 4); got != "Wärm" {
		t.Errorf("must cut by characters, not bytes: %q", got)
	}
}
