package nowcast

import "testing"

func TestAktuelleTexte(t *testing.T) {
	for _, art := range Arten {
		txt, err := Aktuell(art)
		if err != nil {
			t.Fatalf("%s: %v", art, err)
		}
		if txt.Inhalt == "" || len(txt.Pruefsumme) != 64 {
			t.Fatalf("%s: leerer Text oder falsche Prüfsumme %q", art, txt.Pruefsumme)
		}
		again, _ := Fassung(art, txt.Fassung)
		if again.Pruefsumme != txt.Pruefsumme {
			t.Fatalf("%s: Prüfsumme nicht stabil", art)
		}
	}
	if _, err := Aktuell("unbekannt"); err == nil {
		t.Fatal("unbekannte Art muss einen Fehler liefern")
	}
}
