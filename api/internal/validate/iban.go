// Package validate enthält kleine, von mehreren Eintrittspunkten (Onboarding, Portal,
// Service-API) gemeinsam genutzte Prüfungen.
package validate

import (
	"fmt"
	"math/big"
	"strings"
	"unicode"
)

// IBAN prüft eine IBAN nach ISO 13616 (Prüfsumme mod 97). Akzeptiert AT und DE; Leerzeichen
// werden vorher entfernt, Groß-/Kleinschreibung ist egal.
func IBAN(raw string) bool {
	iban := strings.ToUpper(strings.ReplaceAll(raw, " ", ""))
	if len(iban) < 5 {
		return false
	}
	switch iban[:2] {
	case "AT":
		if len(iban) != 20 {
			return false
		}
	case "DE":
		if len(iban) != 22 {
			return false
		}
	default:
		return false
	}
	// Erste 4 Zeichen ans Ende, Buchstaben durch Zahlen ersetzen (A=10 … Z=35)
	rearranged := iban[4:] + iban[:4]
	var numeric strings.Builder
	for _, ch := range rearranged {
		if unicode.IsDigit(ch) {
			numeric.WriteRune(ch)
		} else if ch >= 'A' && ch <= 'Z' {
			fmt.Fprintf(&numeric, "%d", int(ch-'A')+10)
		} else {
			return false
		}
	}
	n := new(big.Int)
	n.SetString(numeric.String(), 10)
	return new(big.Int).Mod(n, big.NewInt(97)).Int64() == 1
}
