package handler

import (
	"strings"
	"testing"
)

func TestNormalizePairingCode(t *testing.T) {
	cases := map[string]string{
		"ABCD1234":      "ABCD1234",
		"abcd-1234":     "ABCD1234",
		" ab cd 12 34 ": "ABCD1234",
		"OIL0-1234":     "0110" + "1234",
		"ABCD123":       "",
		"ABCD12345":     "",
		"ABCU1234":      "", // U gehört nicht zum Alphabet
		"ÄBCD1234":      "",
	}
	for in, want := range cases {
		if got := normalizePairingCode(in); got != want {
			t.Errorf("normalizePairingCode(%q) = %q, want %q", in, got, want)
		}
	}
	code, _ := newPairingCode()
	if normalizePairingCode(strings.ToLower(code[:4])+"-"+code[4:]) != code {
		t.Error("a generated code must survive normalization")
	}
}

func TestNewAppBackendKeyAndName(t *testing.T) {
	k, err := newAppBackendKey()
	if err != nil || !strings.HasPrefix(k, appBackendKeyPrefix) || len(k) != len(appBackendKeyPrefix)+43 {
		t.Errorf("key %q, %v", k, err)
	}
	if _, ok := normalizeAppBackendName("  "); ok {
		t.Error("empty name")
	}
	if n, ok := normalizeAppBackendName(" GrünLicht-API "); !ok || n != "GrünLicht-API" {
		t.Errorf("name %q", n)
	}
	if _, ok := normalizeAppBackendName(strings.Repeat("ä", 61)); ok {
		t.Error("too long")
	}
}
