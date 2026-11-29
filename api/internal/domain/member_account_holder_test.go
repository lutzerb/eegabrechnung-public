package domain

import "testing"

func TestMemberAccountHolderName(t *testing.T) {
	cases := []struct {
		name                       string
		name1, name2, kontoinhaber string
		want                       string
	}{
		{"own account", "Maria", "Muster", "", "Maria Muster"},
		{"single name", "Verein Sonnenstrom", "", "", "Verein Sonnenstrom"},
		{"different holder", "Maria", "Muster", "Max Muster", "Max Muster"},
		{"whitespace-only holder falls back", "Maria", "Muster", "   ", "Maria Muster"},
	}
	for _, c := range cases {
		m := Member{Name1: c.name1, Name2: c.name2, Kontoinhaber: c.kontoinhaber}
		if got := m.AccountHolderName(); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestZaehlpunktLabel(t *testing.T) {
	zp := "AT0010000000000000001000009227526"
	if got := ZaehlpunktLabel(zp, ""); got != zp {
		t.Errorf("without name: %q", got)
	}
	if got := ZaehlpunktLabel(zp, "  "); got != zp {
		t.Errorf("blank name: %q", got)
	}
	if got := ZaehlpunktLabel(zp, " PV Dach Süd "); got != "…1000009227526 – PV Dach Süd" {
		t.Errorf("with name: %q", got)
	}
	long := "Photovoltaikanlage am Dach des Wirtschaftsgebäudes, Ostseite"
	if got := ZaehlpunktLabel(zp, long); got != "…1000009227526 – "+long {
		t.Errorf("name must never be shortened: %q", got)
	}
	if got := ZaehlpunktLabel("AT123", "Kurz"); got != "AT123 – Kurz" {
		t.Errorf("short Zählpunkt stays complete: %q", got)
	}
}
