package serviceapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func TestSignPayload(t *testing.T) {
	ts := time.Unix(1700000000, 0)
	body := []byte(`{"id":"x"}`)
	sig := signPayload("whsec_test", ts, body)
	mac := hmac.New(sha256.New, []byte("whsec_test"))
	mac.Write([]byte("1700000000." + string(body)))
	want := "t=1700000000,v1=" + hex.EncodeToString(mac.Sum(nil))
	if sig != want {
		t.Fatalf("%s != %s", sig, want)
	}
	if signPayload("other", ts, body) == sig || signPayload("whsec_test", ts, []byte("x")) == sig {
		t.Fatal("signature must depend on secret and body")
	}
}

func TestValidateWebhookURL(t *testing.T) {
	bad := []string{"", "not a url", "http://example.com/hook", "ftp://example.com", "https://user:pw@example.com/",
		"https://127.0.0.1/hook", "https://10.0.0.5/", "https://192.168.1.2/", "https://169.254.169.254/latest/meta-data",
		"https://localhost/hook", "https://[::1]/", "https://100.64.1.1/", "https://" + strings.Repeat("a", 2100) + ".example.com/"}
	for _, u := range bad {
		if validateWebhookURL(u, false) == "" {
			t.Errorf("%q must be rejected", u)
		}
	}
	for _, u := range []string{"https://example.com/hook", "https://api.partner.example:8443/x?y=1", "https://8.8.8.8/h"} {
		if msg := validateWebhookURL(u, false); msg != "" {
			t.Errorf("%q rejected: %s", u, msg)
		}
	}
	if validateWebhookURL("http://localhost:9000/h", true) != "" {
		t.Error("dev mode must allow private http targets")
	}
}

func TestBlockedIP(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.169.254", "100.100.0.1", "0.0.0.0", "::1", "fd00::1", "fe80::1", "224.0.0.1"} {
		if !blockedIP(net.ParseIP(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111"} {
		if blockedIP(net.ParseIP(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}

func TestRetrySchedule(t *testing.T) {
	want := []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}
	for i, w := range want {
		if d, ok := retryDelay(i + 1); !ok || d != w {
			t.Errorf("attempt %d: %v %v", i+1, d, ok)
		}
	}
	if _, ok := retryDelay(6); ok {
		t.Error("must give up after the 6th failed attempt")
	}
}

func TestHookVisibility(t *testing.T) {
	org, eegA, eegB := uuid.New(), uuid.New(), uuid.New()
	unbound := &Principal{Key: &repository.APIKey{OrganizationID: org}}
	boundA := &Principal{Key: &repository.APIKey{OrganizationID: org, EegID: &eegA}}
	orgWide := &repository.ServiceWebhook{OrganizationID: org}
	hookA := &repository.ServiceWebhook{OrganizationID: org, EegID: &eegA}
	hookB := &repository.ServiceWebhook{OrganizationID: org, EegID: &eegB}
	foreign := &repository.ServiceWebhook{OrganizationID: uuid.New()}
	cases := []struct {
		p    *Principal
		h    *repository.ServiceWebhook
		want bool
	}{{unbound, orgWide, true}, {unbound, hookA, true}, {unbound, hookB, true}, {unbound, foreign, false},
		{boundA, hookA, true}, {boundA, hookB, false}, {boundA, orgWide, false}, {boundA, foreign, false}}
	for i, c := range cases {
		if hookVisible(c.p, c.h) != c.want {
			t.Errorf("case %d", i)
		}
	}
}

func TestValidateEvents(t *testing.T) {
	if len(validateEvents([]string{EventRunFinalized, EventInvoicePaid})) != 0 {
		t.Fatal("known events must pass")
	}
	if len(validateEvents(nil)) == 0 || len(validateEvents([]string{"nope"})) == 0 {
		t.Fatal("empty/unknown events must fail")
	}
}
