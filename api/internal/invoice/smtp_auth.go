package invoice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

const (
	// SMTPAuthPassword is the default: PLAIN with username/password (or no auth).
	SMTPAuthPassword = "password"
	// SMTPAuthMicrosoftOAuth is XOAUTH2 with a token from the client-credentials
	// flow against the EEG's own Entra app registration.
	SMTPAuthMicrosoftOAuth = "microsoft_oauth"

	// Exchange Online SMTP: scope for application (client-credentials) tokens.
	microsoftSMTPScope = "https://outlook.office365.com/.default"
)

// OAuthConfig identifies the app registration used to fetch SMTP tokens.
type OAuthConfig struct {
	TenantID     string
	ClientID     string
	ClientSecret string
}

// SMTPConfigFromEEG builds the invoice SMTP settings of an EEG, including the
// OAuth settings when the EEG uses Microsoft 365 OAuth.
func SMTPConfigFromEEG(eeg *domain.EEG) SMTPConfig {
	cfg := SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}
	if eeg.SMTPAuthMode == SMTPAuthMicrosoftOAuth {
		cfg.OAuth = &OAuthConfig{
			TenantID:     eeg.SMTPOAuthTenantID,
			ClientID:     eeg.SMTPOAuthClientID,
			ClientSecret: eeg.SMTPOAuthClientSecret,
		}
	}
	return cfg
}

// smtpAuth returns the smtp.Auth for this config (nil = no authentication).
func (c SMTPConfig) smtpAuth() (smtp.Auth, error) {
	if c.Username == "" {
		return nil, nil
	}
	if c.OAuth != nil {
		token, err := FetchMicrosoftToken(context.Background(), *c.OAuth)
		if err != nil {
			return nil, err
		}
		return &xoauth2Auth{username: c.Username, token: token}, nil
	}
	host := c.Host
	if idx := strings.Index(host, ":"); idx != -1 {
		host = host[:idx]
	}
	return smtp.PlainAuth("", c.Username, c.Password, host), nil
}

// Auth is the exported form of smtpAuth for senders outside this package.
func (c SMTPConfig) Auth() (smtp.Auth, error) { return c.smtpAuth() }

// xoauth2Auth implements the XOAUTH2 SASL mechanism (Microsoft/Google).
type xoauth2Auth struct {
	username string
	token    string
}

func (a *xoauth2Auth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	// Like PlainAuth: never send a bearer token over an unencrypted connection.
	if !server.TLS && server.Name != "localhost" && server.Name != "127.0.0.1" && server.Name != "::1" {
		return "", nil, errors.New("xoauth2: unencrypted connection")
	}
	return "XOAUTH2", []byte("user=" + a.username + "\x01auth=Bearer " + a.token + "\x01\x01"), nil
}

func (a *xoauth2Auth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		// The server sends the error as a JSON challenge; an empty response
		// makes it finish with the proper 535 reply.
		return []byte{}, nil
	}
	return nil, nil
}

// --- token fetching ---

type cachedToken struct {
	token   string
	expires time.Time
}

var (
	tokenMu    sync.Mutex
	tokenCache = map[string]cachedToken{}

	// tokenEndpoint is overridden in tests.
	tokenEndpoint = "https://login.microsoftonline.com"
	tokenClient   = &http.Client{Timeout: 15 * time.Second}
)

// tokenKey identifies an app registration in the token cache.
func tokenKey(c OAuthConfig) string {
	sum := sha256.Sum256([]byte(c.TenantID + "\x00" + c.ClientID + "\x00" + c.ClientSecret))
	return hex.EncodeToString(sum[:])
}

// ForgetMicrosoftToken drops the cached token. Called after the SMTP server rejected the login:
// a token issued before a permission was granted (SMTP.SendAsApp, consent) lacks the role and
// would otherwise keep failing until it expires.
func ForgetMicrosoftToken(c OAuthConfig) {
	tokenMu.Lock()
	delete(tokenCache, tokenKey(c))
	tokenMu.Unlock()
}

// FetchMicrosoftToken returns an access token for Exchange Online SMTP. Tokens
// are cached per app registration until shortly before they expire.
func FetchMicrosoftToken(ctx context.Context, c OAuthConfig) (string, error) {
	if c.TenantID == "" || c.ClientID == "" || c.ClientSecret == "" {
		return "", errors.New("microsoft oauth: tenant id, client id and client secret are required")
	}
	key := tokenKey(c)

	tokenMu.Lock()
	defer tokenMu.Unlock()
	if t, ok := tokenCache[key]; ok && time.Now().Before(t.expires) {
		return t.token, nil
	}

	form := url.Values{
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"scope":         {microsoftSMTPScope},
		"grant_type":    {"client_credentials"},
	}
	endpoint := tokenEndpoint + "/" + url.PathEscape(c.TenantID) + "/oauth2/v2.0/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("microsoft oauth: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := tokenClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("microsoft oauth: token request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tr struct {
		AccessToken      string `json:"access_token"`
		ExpiresIn        int    `json:"expires_in"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &tr)
	if resp.StatusCode != http.StatusOK || tr.AccessToken == "" {
		desc := tr.ErrorDescription
		// Entra appends "Trace ID: …  Correlation ID: …  Timestamp: …" (usually after a line break).
		if i := strings.Index(desc, "Trace ID:"); i >= 0 {
			desc = desc[:i]
		}
		desc = strings.TrimSpace(desc)
		if tr.Error == "" {
			return "", fmt.Errorf("microsoft oauth: token request failed (HTTP %d)", resp.StatusCode)
		}
		return "", fmt.Errorf("microsoft oauth: %s: %s", tr.Error, desc)
	}
	ttl := time.Duration(tr.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	tokenCache[key] = cachedToken{token: tr.AccessToken, expires: time.Now().Add(ttl - 5*time.Minute)}
	return tr.AccessToken, nil
}
