package handler

import "testing"

func TestFactorChangeBlockedReason(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name    string
		status  *string
		blocked bool
	}{
		{"no registration process (legacy)", nil, false},
		{"confirmed", str("confirmed"), false},
		{"completed", str("completed"), false},
		{"rejected", str("rejected"), true},
		{"error", str("error"), true},
		{"pending", str("pending"), true},
		{"sent", str("sent"), true},
		{"first_confirmed", str("first_confirmed"), true},
	}
	for _, c := range cases {
		if got := factorChangeBlockedReason(c.status) != ""; got != c.blocked {
			t.Errorf("%s: blocked=%v, want %v", c.name, got, c.blocked)
		}
	}
}
