package invoice

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func resetTokenState(t *testing.T, endpoint string) {
	t.Helper()
	old := tokenEndpoint
	tokenEndpoint = endpoint
	tokenMu.Lock()
	tokenCache = map[string]cachedToken{}
	tokenMu.Unlock()
	t.Cleanup(func() { tokenEndpoint = old })
}

func TestXOAuth2Start(t *testing.T) {
	a := &xoauth2Auth{username: "rechnung@example.at", token: "tok123"}
	mech, ir, err := a.Start(&smtp.ServerInfo{Name: "smtp.office365.com", TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	if mech != "XOAUTH2" {
		t.Fatalf("mechanism = %q", mech)
	}
	want := "user=rechnung@example.at\x01auth=Bearer tok123\x01\x01"
	if string(ir) != want {
		t.Fatalf("initial response = %q, want %q", ir, want)
	}
	// Server error challenge is answered with an empty response.
	resp, err := a.Next([]byte(`{"status":"401"}`), true)
	if err != nil || resp == nil || len(resp) != 0 {
		t.Fatalf("Next on challenge = %v, %v", resp, err)
	}
}

func TestXOAuth2RefusesUnencrypted(t *testing.T) {
	a := &xoauth2Auth{username: "u", token: "t"}
	if _, _, err := a.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: false}); err == nil {
		t.Fatal("expected error on unencrypted connection")
	}
	if _, _, err := a.Start(&smtp.ServerInfo{Name: "localhost", TLS: false}); err != nil {
		t.Fatalf("localhost should be allowed: %v", err)
	}
}

func TestFetchMicrosoftTokenAndCache(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/tenant-1/oauth2/v2.0/token" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" ||
			r.Form.Get("scope") != "https://outlook.office365.com/.default" ||
			r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "sec" {
			t.Errorf("unexpected form: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"abc","expires_in":3600}`))
	}))
	defer srv.Close()
	resetTokenState(t, srv.URL)

	cfg := OAuthConfig{TenantID: "tenant-1", ClientID: "cid", ClientSecret: "sec"}
	for i := 0; i < 3; i++ {
		tok, err := FetchMicrosoftToken(context.Background(), cfg)
		if err != nil || tok != "abc" {
			t.Fatalf("token = %q, err = %v", tok, err)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("token endpoint called %d times, want 1 (cache)", n)
	}
	// A different secret must not hit the cache.
	cfg.ClientSecret = "sec"
	if _, err := FetchMicrosoftToken(context.Background(), OAuthConfig{TenantID: "tenant-1", ClientID: "cid", ClientSecret: "sec"}); err != nil {
		t.Fatal(err)
	}
}

func TestFetchMicrosoftTokenError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided. Trace ID: x Correlation ID: y"}`))
	}))
	defer srv.Close()
	resetTokenState(t, srv.URL)

	_, err := FetchMicrosoftToken(context.Background(), OAuthConfig{TenantID: "t", ClientID: "c", ClientSecret: "s"})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "invalid_client") || !strings.Contains(msg, "AADSTS7000215") {
		t.Fatalf("error lacks reason: %s", msg)
	}
	if strings.Contains(msg, "Trace ID") || strings.Contains(msg, "s\"") {
		t.Fatalf("error should be cut before the trace ID: %s", msg)
	}
	if _, err := FetchMicrosoftToken(context.Background(), OAuthConfig{TenantID: "t"}); err == nil {
		t.Fatal("expected error for missing client data")
	}
}

func TestSMTPConfigFromEEG(t *testing.T) {
	e := &domain.EEG{SMTPHost: "h:587", SMTPFrom: "f@x.at", SMTPUser: "u@x.at", SMTPPassword: "pw"}
	if c := SMTPConfigFromEEG(e); c.OAuth != nil || c.Password != "pw" {
		t.Fatalf("password mode: %+v", c)
	}
	e.SMTPAuthMode = SMTPAuthMicrosoftOAuth
	e.SMTPOAuthTenantID, e.SMTPOAuthClientID, e.SMTPOAuthClientSecret = "t", "c", "s"
	c := SMTPConfigFromEEG(e)
	if c.OAuth == nil || c.OAuth.TenantID != "t" || c.OAuth.ClientSecret != "s" {
		t.Fatalf("oauth mode: %+v", c)
	}
}

func TestForgetMicrosoftToken(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"access_token":"abc","expires_in":3600}`))
	}))
	defer srv.Close()
	resetTokenState(t, srv.URL)

	cfg := OAuthConfig{TenantID: "t", ClientID: "c", ClientSecret: "s"}
	_, _ = FetchMicrosoftToken(context.Background(), cfg)
	_, _ = FetchMicrosoftToken(context.Background(), cfg)
	ForgetMicrosoftToken(cfg)
	_, _ = FetchMicrosoftToken(context.Background(), cfg)
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("token endpoint called %d times, want 2 (cache, then refetch after forget)", n)
	}
}
