// Package nowcast enthält die Texte, die eine EEG für den Now-Cast annimmt: die
// Freigabe der Gemeinschaftsdaten und den AV-Vertrag mit dem Betreiber des Dienstes.
package nowcast

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
)

//go:embed texte/*.txt
var texteFS embed.FS

// Arten der annehmbaren Texte.
const (
	ArtFreigabe = "freigabe"
	ArtAVV      = "avv"
)

// Arten in der Reihenfolge, in der sie angenommen werden.
var Arten = []string{ArtFreigabe, ArtAVV}

// aktuelleFassung ist die Fassung, die neu angenommen werden muss. Eine neue
// Fassung bekommt eine eigene Datei texte/<art>-<fassung>.txt; ältere bleiben
// liegen, damit angenommene Texte nachlesbar sind.
var aktuelleFassung = map[string]string{
	ArtFreigabe: "1.0",
	ArtAVV:      "1.0",
}

// Text ist eine Fassung eines annehmbaren Texts.
type Text struct {
	Art        string `json:"art"`
	Fassung    string `json:"fassung"`
	Inhalt     string `json:"inhalt"`
	Pruefsumme string `json:"pruefsumme"` // SHA-256 über den Inhalt, hex
}

// Aktuell liefert die aktuelle Fassung des Texts dieser Art.
func Aktuell(art string) (Text, error) {
	f, ok := aktuelleFassung[art]
	if !ok {
		return Text{}, fmt.Errorf("unbekannte Art %q", art)
	}
	return Fassung(art, f)
}

// Fassung liefert eine bestimmte Fassung des Texts dieser Art.
func Fassung(art, fassung string) (Text, error) {
	b, err := texteFS.ReadFile("texte/" + art + "-" + fassung + ".txt")
	if err != nil {
		return Text{}, fmt.Errorf("text %s %s: %w", art, fassung, err)
	}
	sum := sha256.Sum256(b)
	return Text{Art: art, Fassung: fassung, Inhalt: string(b), Pruefsumme: hex.EncodeToString(sum[:])}, nil
}
