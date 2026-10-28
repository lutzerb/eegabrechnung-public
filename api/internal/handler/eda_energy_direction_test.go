package handler

import "testing"

// The meter point's Energierichtung wins over the request body; the body only
// counts when no meter point row exists yet, CONSUMPTION is the last fallback.
func TestResolveEnergyDirection(t *testing.T) {
	cases := []struct {
		name      string
		meter     string
		requested string
		want      string
	}{
		{"meter point wins over contradicting request", "GENERATION", "CONSUMPTION", "GENERATION"},
		{"meter point used when request is empty", "GENERATION", "", "GENERATION"},
		{"matching request", "CONSUMPTION", "CONSUMPTION", "CONSUMPTION"},
		{"request used without meter point", "", "GENERATION", "GENERATION"},
		{"fallback without meter point and request", "", "", "CONSUMPTION"},
	}
	for _, c := range cases {
		if got := resolveEnergyDirection("AT0000000000000000000000000000001", c.meter, c.requested); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
