package domain

import "testing"

func TestMemberFullName(t *testing.T) {
	cases := []struct {
		titel, name1, name2, want string
	}{
		{"", "Maria", "Muster", "Maria Muster"},
		{"Dr.", "Maria", "Muster", "Dr. Maria Muster"},
		{"Dipl.-Ing. Mag.", "Max", "Muster", "Dipl.-Ing. Mag. Max Muster"},
		{"  DI  ", " Max", "Muster ", "DI Max Muster"},
		{"", "Verein Sonnenstrom", "", "Verein Sonnenstrom"},
		{"", "", "", ""},
	}
	for _, c := range cases {
		m := Member{Titel: c.titel, Name1: c.name1, Name2: c.name2}
		if got := m.FullName(); got != c.want {
			t.Errorf("FullName(%q, %q, %q) = %q, want %q", c.titel, c.name1, c.name2, got, c.want)
		}
	}
	// Bankdaten bleiben ohne Titel
	m := Member{Titel: "Dr.", Name1: "Maria", Name2: "Muster"}
	if got := m.AccountHolderName(); got != "Maria Muster" {
		t.Errorf("AccountHolderName mit Titel = %q, want ohne Titel", got)
	}
}
