package serviceapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// Scopes der Service-API.
const (
	ScopeMasterRead     = "master:read"
	ScopeMasterWrite    = "master:write"
	ScopeReadingsWrite  = "readings:write"
	ScopeReadingsRead   = "readings:read"
	ScopeBillingRun     = "billing:run"
	ScopeBillingRead    = "billing:read"
	ScopeInvoicesSend   = "invoices:send"
	ScopePaymentsWrite  = "payments:write"
	ScopeSepaRead       = "sepa:read"
	ScopeWebhooksManage = "webhooks:manage"
)

// AllScopes enthält alle gültigen Scopes (Validierung bei der Schlüsselerzeugung).
var AllScopes = []string{
	ScopeMasterRead, ScopeMasterWrite, ScopeReadingsWrite, ScopeReadingsRead, ScopeBillingRun,
	ScopeBillingRead, ScopeInvoicesSend, ScopePaymentsWrite, ScopeSepaRead, ScopeWebhooksManage,
}

// ValidScope meldet, ob s ein bekannter Scope ist.
func ValidScope(s string) bool {
	for _, a := range AllScopes {
		if a == s {
			return true
		}
	}
	return false
}

const keyRandomBytes = 32

// GenerateKey erzeugt einen neuen Schlüssel. live=false ergibt das Präfix sk_test_ (Sandbox).
// Rückgabe: Klartext (nur einmal anzeigen!), Anzeige-Präfix und der zu speichernde Hash.
func GenerateKey(live bool) (plaintext, prefix, hash string, err error) {
	buf := make([]byte, keyRandomBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", fmt.Errorf("random: %w", err)
	}
	env := "sk_test_"
	if live {
		env = "sk_live_"
	}
	plaintext = env + base64.RawURLEncoding.EncodeToString(buf)
	return plaintext, plaintext[:len(env)+4], HashKey(plaintext), nil
}

// HashKey liefert den SHA-256-Hash (hex) eines Klartext-Schlüssels. Die Schlüssel haben
// 256 Bit Zufall, ein schneller Hash genügt (kein Passwort-Hashing nötig).
func HashKey(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}
