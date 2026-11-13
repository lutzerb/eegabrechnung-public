package handler

// App-Schnittstelle Stufe 1, Portal-Tab „App verbinden“.
//
// Das Portal zeigt einen QR-Code und einen Kurzcode, mit denen sich eine Mitglieder-App
// anmeldet. Beide zeigen auf dieselbe Zeile in app_login_tokens (Herkunft qr). Der QR
// trägt https://<portal-host>/app/pair?t=<JWT>; das JWT {tok, iat, exp} ist ES256-signiert
// und enthält nur das Roh-Token, keine Mitgliedsdaten. Das Roh-Token steht nur im QR,
// nie in der JSON-Antwort und nie in der Datenbank.
//
// Ausgeschaltet (Standard), solange APP_INTERFACE_ENABLED nicht "true" ist; dazu
// braucht es APP_QR_KID und APP_QR_PRIVKEY. Der Tab erscheint nur, wenn die
// Organisation ein aktives App-Backend hat (app_backend.go), das die Tokens einlöst.
// Bestätigung und Geräteliste folgen in einem eigenen PR.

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
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lutzerb/eegabrechnung/internal/repository"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	envAppInterfaceEnabled = "APP_INTERFACE_ENABLED"
	envAppQRKid            = "APP_QR_KID"
	envAppQRPrivKey        = "APP_QR_PRIVKEY"
	envAppQRTTL            = "APP_QR_TTL_SECONDS"
	envAppIOSURL           = "APP_IOS_URL"
	envAppAndroidURL       = "APP_ANDROID_URL"
	envAppIOSAppIDs        = "APP_IOS_APP_IDS"
	envAppAndroidPackages  = "APP_ANDROID_PACKAGES"
	envAppInvoiceURLKey    = "APP_INVOICE_URL_SIGNING_KEY"
	envAppDisplayName      = "APP_DISPLAY_NAME"

	defaultAppQRTTL = 180 * time.Second
	maxAppQRTTL     = 15 * time.Minute
)

// AppConnectConfig is the configuration of the "App verbinden" tab, read once at startup.
type AppConnectConfig struct {
	Enabled    bool
	Kid        string
	Key        *ecdsa.PrivateKey
	TTL        time.Duration
	IOSURL     string
	AndroidURL string

	// Öffentliche Endpunkte (app_public.go): App-IDs für apple-app-site-association,
	// Android-Pakete mit Zertifikats-Fingerprints für assetlinks.json, Schlüssel der
	// signierten PDF-Links und der Name der App auf der Ausweichseite.
	IOSAppIDs     []string
	AndroidApps   []AndroidApp
	InvoiceURLKey string
	DisplayName   string
}

// AndroidApp is a package name with the SHA-256 fingerprints of its signing certificates.
type AndroidApp struct {
	Package      string
	Fingerprints []string
}

var (
	reIOSAppID   = regexp.MustCompile(`^[A-Z0-9]{10}\.[A-Za-z0-9.-]+$`)
	reAndroidPkg = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)
	reCertSHA256 = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)
)

const maxDisplayNameN = 60

// parseAppDisplayName checks APP_DISPLAY_NAME: at most 60 characters, no control
// characters and none of < > " ' & (the name is shown on /app/pair and returned by
// /public/app/info to other consumers).
func parseAppDisplayName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxDisplayNameN || strings.ContainsAny(s, "<>\"'&") {
		return "", fmt.Errorf("%s must have at most %d characters and none of < > \" ' &", envAppDisplayName, maxDisplayNameN)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%s must not contain control characters", envAppDisplayName)
		}
	}
	return s, nil
}

// parseIOSAppIDs reads "TEAMID.bundle.id,TEAMID.other" (comma-separated).
func parseIOSAppIDs(s string) ([]string, error) {
	var out []string
	for _, v := range strings.Split(s, ",") {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if !reIOSAppID.MatchString(v) {
			return nil, fmt.Errorf("invalid iOS app id %q (expected TEAMID.bundle.id)", v)
		}
		out = append(out, v)
	}
	return out, nil
}

// parseAndroidApps reads "pkg=FP|FP,pkg2=FP" with fingerprints as AA:BB:… (32 bytes).
func parseAndroidApps(s string) ([]AndroidApp, error) {
	var out []AndroidApp
	for _, entry := range strings.Split(s, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		pkg, fps, ok := strings.Cut(entry, "=")
		pkg = strings.TrimSpace(pkg)
		if !ok || !reAndroidPkg.MatchString(pkg) {
			return nil, fmt.Errorf("invalid Android entry %q (expected package=FP|FP)", entry)
		}
		app := AndroidApp{Package: pkg}
		for _, fp := range strings.Split(fps, "|") {
			fp = strings.ToUpper(strings.TrimSpace(fp))
			if fp == "" {
				continue
			}
			if !reCertSHA256.MatchString(fp) {
				return nil, fmt.Errorf("invalid SHA-256 fingerprint for %s", pkg)
			}
			app.Fingerprints = append(app.Fingerprints, fp)
		}
		if len(app.Fingerprints) == 0 {
			return nil, fmt.Errorf("no fingerprint for %s", pkg)
		}
		out = append(out, app)
	}
	return out, nil
}

// LoadAppConnectConfig reads the configuration from the environment. With
// APP_INTERFACE_ENABLED=true but a missing or unreadable key it returns a disabled
// config and an error for the startup log.
func LoadAppConnectConfig(getenv func(string) string) (AppConnectConfig, error) {
	cfg := AppConnectConfig{
		TTL:        defaultAppQRTTL,
		IOSURL:     safeStoreURL(getenv(envAppIOSURL)),
		AndroidURL: safeStoreURL(getenv(envAppAndroidURL)),
	}
	// Der Anzeigename wird auch bei ausgeschalteter Schnittstelle geprüft, damit ein
	// Fehler schon vor dem Einschalten im Startprotokoll steht.
	displayName, nameErr := parseAppDisplayName(getenv(envAppDisplayName))
	if strings.TrimSpace(getenv(envAppInterfaceEnabled)) != "true" {
		return cfg, nameErr
	}
	if nameErr != nil {
		return cfg, nameErr
	}
	if v := strings.TrimSpace(getenv(envAppQRTTL)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || time.Duration(n)*time.Second > maxAppQRTTL {
			return cfg, fmt.Errorf("%s must be between 1 and %d seconds", envAppQRTTL, int(maxAppQRTTL.Seconds()))
		}
		cfg.TTL = time.Duration(n) * time.Second
	}
	cfg.Kid = strings.TrimSpace(getenv(envAppQRKid))
	keyText := strings.TrimSpace(getenv(envAppQRPrivKey))
	if cfg.Kid == "" || keyText == "" {
		return cfg, fmt.Errorf("%s is true but %s or %s is not set", envAppInterfaceEnabled, envAppQRKid, envAppQRPrivKey)
	}
	key, err := parseAppSigningKey(keyText)
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", envAppQRPrivKey, err)
	}
	cfg.Key = key
	if cfg.IOSAppIDs, err = parseIOSAppIDs(getenv(envAppIOSAppIDs)); err != nil {
		return cfg, fmt.Errorf("%s: %w", envAppIOSAppIDs, err)
	}
	if cfg.AndroidApps, err = parseAndroidApps(getenv(envAppAndroidPackages)); err != nil {
		return cfg, fmt.Errorf("%s: %w", envAppAndroidPackages, err)
	}
	cfg.InvoiceURLKey = strings.TrimSpace(getenv(envAppInvoiceURLKey))
	if cfg.InvoiceURLKey != "" && len(cfg.InvoiceURLKey) < 32 {
		return cfg, fmt.Errorf("%s must have at least 32 characters", envAppInvoiceURLKey)
	}
	cfg.DisplayName = displayName
	cfg.Enabled = true
	return cfg, nil
}

// safeStoreURL keeps only https links (store buttons are rendered as plain links).
func safeStoreURL(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return ""
	}
	return s
}

// parseAppSigningKey reads a P-256 private key as PEM (SEC 1 or PKCS #8) or, as in the
// GrünLicht fork, multibase-encoded (the last 32 bytes are the private scalar).
func parseAppSigningKey(s string) (*ecdsa.PrivateKey, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, `\n`, "\n"))
	if strings.HasPrefix(s, "-----BEGIN") {
		block, _ := pem.Decode([]byte(s))
		if block == nil {
			return nil, errors.New("invalid PEM")
		}
		var key *ecdsa.PrivateKey
		if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			key = k
		} else if k8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes); err8 == nil {
			ek, ok := k8.(*ecdsa.PrivateKey)
			if !ok {
				return nil, errors.New("PKCS #8 key is not an EC key")
			}
			key = ek
		} else {
			return nil, errors.New("unsupported PEM key")
		}
		if key.Curve != elliptic.P256() {
			return nil, errors.New("key must be P-256")
		}
		return key, nil
	}
	raw, err := decodeMultibase(s)
	if err != nil {
		return nil, err
	}
	if len(raw) < 32 {
		return nil, fmt.Errorf("decoded key too short: %d bytes", len(raw))
	}
	scalar := raw[len(raw)-32:]
	d := new(big.Int).SetBytes(scalar)
	if d.Sign() == 0 || d.Cmp(elliptic.P256().Params().N) >= 0 {
		return nil, errors.New("invalid P-256 private scalar")
	}
	key := &ecdsa.PrivateKey{D: d}
	key.PublicKey.Curve = elliptic.P256()
	key.PublicKey.X, key.PublicKey.Y = elliptic.P256().ScalarBaseMult(scalar)
	return key, nil
}

// decodeMultibase decodes base58btc (z), base64url (u/U), base64 (m/M) and base16 (f/F).
func decodeMultibase(s string) ([]byte, error) {
	if s == "" {
		return nil, errors.New("empty multibase string")
	}
	prefix, rest := s[0], s[1:]
	switch prefix {
	case 'z':
		return base58Decode(rest)
	case 'u':
		return base64.RawURLEncoding.DecodeString(rest)
	case 'U':
		return base64.URLEncoding.DecodeString(rest)
	case 'm':
		return base64.RawStdEncoding.DecodeString(rest)
	case 'M':
		return base64.StdEncoding.DecodeString(rest)
	case 'f', 'F':
		return hex.DecodeString(strings.ToLower(rest))
	default:
		return nil, fmt.Errorf("unsupported multibase prefix %q", string(prefix))
	}
}

// base58Decode decodes a base58btc (Bitcoin alphabet) string.
func base58Decode(s string) ([]byte, error) {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	result := big.NewInt(0)
	radix := big.NewInt(58)
	for _, c := range s {
		idx := strings.IndexRune(alphabet, c)
		if idx < 0 {
			return nil, fmt.Errorf("invalid base58 char %q", string(c))
		}
		result.Mul(result, radix)
		result.Add(result, big.NewInt(int64(idx)))
	}
	decoded := result.Bytes()
	leading := 0
	for _, c := range s {
		if c != '1' {
			break
		}
		leading++
	}
	out := make([]byte, leading+len(decoded))
	copy(out[leading:], decoded)
	return out, nil
}

// signAppJWT builds a compact ES256 JWT header{alg,typ,kid}.payload{tok,iat,exp}.signature.
func signAppJWT(key *ecdsa.PrivateKey, kid, tok string, now time.Time, ttl time.Duration) (string, error) {
	header, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
		Kid string `json:"kid"`
	}{"ES256", "JWT", kid})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(struct {
		Tok string `json:"tok"`
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
	}{tok, now.Unix(), now.Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	b64 := base64.RawURLEncoding
	input := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64) // R || S, je 32 Byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig), nil
}

// crockfordAlphabet: Crockford-Base32 ohne I, L, O, U.
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newPairingCode returns 8 Crockford-Base32 characters (32^8 ≈ 2^40). 256 % 32 == 0,
// so the modulo mapping is unbiased.
func newPairingCode() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i, v := range b {
		b[i] = crockfordAlphabet[int(v)%32]
	}
	return string(b), nil
}

// newAppLoginToken returns 32 random bytes as base64url without padding.
func newAppLoginToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// appPairLink builds https://<portal-host>/app/pair?t=<jwt> from the organization's
// portal_base_url ("" if that is not an absolute http(s) URL).
func appPairLink(portalBaseURL, jwt string) string {
	u, err := url.Parse(strings.TrimSpace(portalBaseURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/app/pair?t=" + url.QueryEscape(jwt)
}

// SetAppConnectLimit sets the per-member limit for new QR codes.
func (h *MemberPortalHandler) SetAppConnectLimit(l portalKeyLimiter) { h.appConnectLimit = l }

// SetAppConnect gives the portal handler the "App verbinden" configuration.
func (h *MemberPortalHandler) SetAppConnect(cfg AppConnectConfig) { h.appConnect = cfg }

// GetAppStatus handles GET /api/v1/public/portal/app → {"enabled": bool}. The portal
// shows the tab "App verbinden" only when the app interface is on and the EEG's
// organization has an active app backend.
func (h *MemberPortalHandler) GetAppStatus(w http.ResponseWriter, r *http.Request) {
	_, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	enabled := false
	if h.appConnect.Enabled {
		eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
		if err != nil {
			slog.Error("app status: EEG lookup failed", "error", err, "eeg_id", eegID)
			jsonError(w, "query error", http.StatusInternalServerError)
			return
		}
		enabled = h.appBackendAvailable(r.Context(), eeg)
	}
	jsonOK(w, map[string]bool{"enabled": enabled})
}

// GetAppConnect handles POST /api/v1/public/portal/app/connect: creates a login token
// (source qr) with a short code and returns the QR as PNG data URL, the app link, the
// short code, its lifetime and the store links. 404 while the app interface is off.
func (h *MemberPortalHandler) GetAppConnect(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.portalAuth(r)
	if !ok {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	cfg := h.appConnect
	if !cfg.Enabled || cfg.Key == nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if h.appConnectLimit != nil && !h.appConnectLimit.Allow(memberID.String()) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		slog.Error("app connect: EEG lookup failed", "error", err, "eeg_id", eegID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	if !h.appBackendAvailable(r.Context(), eeg) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	token, err := newAppLoginToken()
	if err != nil {
		jsonError(w, "failed to create token", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	jwtStr, err := signAppJWT(cfg.Key, cfg.Kid, token, now, cfg.TTL)
	if err != nil {
		jsonError(w, "failed to sign token", http.StatusInternalServerError)
		return
	}
	link := appPairLink(eeg.PortalBaseURL, jwtStr)
	if link == "" {
		jsonError(w, "portal address of the organization not configured", http.StatusServiceUnavailable)
		return
	}
	// Der neue QR ersetzt die noch gültigen QR-Tokens des Mitglieds (im selben Statement).
	// Wiederholt wird nur bei einer Kollision des Kurzcodes (bei 2^40 Codes praktisch
	// ausgeschlossen), jeder andere Fehler bricht ab.
	var code string
	for attempt := 0; ; attempt++ {
		if code, err = newPairingCode(); err != nil {
			jsonError(w, "failed to create code", http.StatusInternalServerError)
			return
		}
		err = h.portalRepo.CreateAppLoginToken(r.Context(), sha256Hex(token), sha256Hex(code), memberID, "qr", cfg.TTL)
		if err == nil {
			break
		}
		if !repository.IsAppLoginCodeCollision(err) || attempt >= 4 {
			slog.Error("app connect: storing login token failed", "error", err, "member_id", memberID)
			jsonError(w, "failed to store token", http.StatusInternalServerError)
			return
		}
	}
	// 512 px, im Portal halb so groß dargestellt: scharfe Module bei dichtem Inhalt.
	png, err := qrcode.Encode(link, qrcode.Medium, 512)
	if err != nil {
		jsonError(w, "failed to render qr", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]any{
		"qr":           "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		"app_link":     link,
		"pairing_code": code,
		"expires_in":   int(cfg.TTL.Seconds()),
		"ios_url":      cfg.IOSURL,
		"android_url":  cfg.AndroidURL,
	})
}
