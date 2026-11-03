package handler

import (
	"strings"
	"testing"
)

func TestNormalizeLoadPeakInfoURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "", true},
		{"   ", "", true},
		{"https://example.at/blog/lastspitze", "https://example.at/blog/lastspitze", true},
		{"  https://example.at/x?a=1#b  ", "https://example.at/x?a=1#b", true},
		{"HTTPS://example.at/", "HTTPS://example.at/", true},
		{"http://example.at/", "", false},
		{"javascript:alert(1)", "", false},
		{"example.at/blog", "", false},
		{"https://", "", false},
		{"https://example.at/a b", "", false},
		{"https://example.at/\"x\"", "", false},
		{"https://example.at/" + strings.Repeat("a", 500), "", false},
	}
	for _, c := range cases {
		got, ok := normalizeLoadPeakInfoURL(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("normalizeLoadPeakInfoURL(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
