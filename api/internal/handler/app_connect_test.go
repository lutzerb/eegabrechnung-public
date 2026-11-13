package handler

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func testAppKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadAppConnectConfig(t *testing.T) {
	key := testAppKey(t)
	der, _ := x509.MarshalECPrivateKey(key)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	scalar := make([]byte, 32)
	key.D.FillBytes(scalar)
	multibase := "u" + base64.RawURLEncoding.EncodeToString(append([]byte{0x86, 0x26}, scalar...))

	cfg, err := LoadAppConnectConfig(envOf(map[string]string{}))
	if err != nil || cfg.Enabled || cfg.TTL != 180*time.Second {
		t.Errorf("default: %+v, %v", cfg, err)
	}
	cfg, err = LoadAppConnectConfig(envOf(map[string]string{envAppInterfaceEnabled: "true"}))
	if err == nil || cfg.Enabled {
		t.Errorf("enabled without key must stay off with an error: %+v, %v", cfg, err)
	}
	for name, k := range map[string]string{"pem": pemKey, "pem-escaped": strings.ReplaceAll(pemKey, "\n", `\n`), "multibase": multibase} {
		cfg, err = LoadAppConnectConfig(envOf(map[string]string{
			envAppInterfaceEnabled: "true", envAppQRKid: "did:example:123#key", envAppQRPrivKey: k,
			envAppQRTTL: "120", envAppIOSURL: "https://apps.example/app", envAppAndroidURL: "http://play.example/app",
		}))
		if err != nil || !cfg.Enabled || cfg.TTL != 120*time.Second {
			t.Errorf("%s: %+v, %v", name, cfg, err)
			continue
		}
		if cfg.Key.D.Cmp(key.D) != 0 || cfg.Key.X.Cmp(key.X) != 0 {
			t.Errorf("%s: wrong key", name)
		}
		if cfg.IOSURL != "https://apps.example/app" || cfg.AndroidURL != "" {
			t.Errorf("%s: store links %q %q", name, cfg.IOSURL, cfg.AndroidURL)
		}
	}
	for _, ttl := range []string{"0", "-5", "abc", "901"} {
		if _, err := LoadAppConnectConfig(envOf(map[string]string{
			envAppInterfaceEnabled: "true", envAppQRKid: "k", envAppQRPrivKey: pemKey, envAppQRTTL: ttl,
		})); err == nil {
			t.Errorf("ttl %q must be rejected", ttl)
		}
	}
	if _, err := LoadAppConnectConfig(envOf(map[string]string{
		envAppInterfaceEnabled: "true", envAppQRKid: "k", envAppQRPrivKey: "u" + base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
	})); err == nil {
		t.Error("zero scalar must be rejected")
	}
}

func TestSignAppJWT(t *testing.T) {
	key := testAppKey(t)
	now := time.Unix(1_800_000_000, 0)
	tok, err := newAppLoginToken()
	if err != nil || len(tok) != 43 {
		t.Fatalf("token %q, %v", tok, err)
	}
	jwtStr, err := signAppJWT(key, "did:example:123#key", tok, now, 180*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwtStr, ".")
	if len(parts) != 3 {
		t.Fatalf("parts = %d", len(parts))
	}
	var h struct{ Alg, Typ, Kid string }
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	_ = json.Unmarshal(hb, &h)
	if h.Alg != "ES256" || h.Typ != "JWT" || h.Kid != "did:example:123#key" {
		t.Errorf("header = %+v", h)
	}
	var p map[string]any
	pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(pb, &p)
	if p["tok"] != tok || p["iat"] != float64(now.Unix()) || p["exp"] != float64(now.Unix()+180) || len(p) != 3 {
		t.Errorf("payload = %v", p)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("signature does not verify")
	}
}

func TestNewPairingCode(t *testing.T) {
	for i := 0; i < 200; i++ {
		c, err := newPairingCode()
		if err != nil || len(c) != 8 {
			t.Fatalf("code %q, %v", c, err)
		}
		for _, ch := range c {
			if !strings.ContainsRune(crockfordAlphabet, ch) {
				t.Fatalf("code %q has %q", c, ch)
			}
		}
	}
	if sha256Hex("ABCD1234") != hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte("ABCD1234")); return s[:] }()) {
		t.Error("sha256Hex")
	}
}

func TestAppPairLink(t *testing.T) {
	got := appPairLink("https://Portal.Example.at/irgendwo/", "a.b.c")
	if got != "https://Portal.Example.at/app/pair?t=a.b.c" {
		t.Errorf("link = %q", got)
	}
	u, _ := url.Parse(got)
	if u.Query().Get("t") != "a.b.c" {
		t.Errorf("t = %q", u.Query().Get("t"))
	}
	for _, base := range []string{"", "portal.example.at", "ftp://x"} {
		if appPairLink(base, "x") != "" {
			t.Errorf("%q must give no link", base)
		}
	}
}

func TestIsAppLoginCodeCollision(t *testing.T) {
	collision := fmt.Errorf("insert app login token: %w",
		&pgconn.PgError{Code: "23505", ConstraintName: "idx_app_login_tokens_code_hash"})
	if !repository.IsAppLoginCodeCollision(collision) {
		t.Error("short code collision must be retried")
	}
	for _, err := range []error{
		&pgconn.PgError{Code: "23505", ConstraintName: "app_login_tokens_token_hash_key"},
		&pgconn.PgError{Code: "23503", ConstraintName: "app_login_tokens_member_id_fkey"},
		errors.New("connection refused"),
	} {
		if repository.IsAppLoginCodeCollision(err) {
			t.Errorf("%v must not be retried", err)
		}
	}
}
