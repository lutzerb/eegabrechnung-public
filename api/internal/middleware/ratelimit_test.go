package middleware

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		name  string
		trust bool
		hdr   map[string]string
		want  string
	}{
		{"nur RemoteAddr", false, nil, "10.42.0.7"},
		{"CF-Connecting-IP ohne Vertrauen ignoriert", false, map[string]string{"CF-Connecting-IP": "198.51.100.4"}, "10.42.0.7"},
		{"CF-Connecting-IP mit Vertrauen", true, map[string]string{"CF-Connecting-IP": "198.51.100.4"}, "198.51.100.4"},
		{"X-Real-IP ohne Vertrauen ignoriert", false, map[string]string{"X-Real-IP": "203.0.113.9"}, "10.42.0.7"},
		{"X-Forwarded-For ohne Vertrauen ignoriert", false, map[string]string{"X-Forwarded-For": "1.2.3.4"}, "10.42.0.7"},
		{"X-Real-IP mit Vertrauen", true, map[string]string{"X-Real-IP": "203.0.113.9"}, "203.0.113.9"},
		{"CF hat Vorrang", true, map[string]string{"CF-Connecting-IP": "198.51.100.4", "X-Real-IP": "203.0.113.9"}, "198.51.100.4"},
		{"XFF: letzter Eintrag, erster gefälscht", true, map[string]string{"X-Forwarded-For": "1.2.3.4, 203.0.113.9"}, "203.0.113.9"},
		{"XFF einzeln", true, map[string]string{"X-Forwarded-For": "203.0.113.9"}, "203.0.113.9"},
		{"X-Real-IP schlägt XFF", true, map[string]string{"X-Real-IP": "203.0.113.9", "X-Forwarded-For": "1.2.3.4, 5.6.7.8"}, "203.0.113.9"},
	}
	defer SetTrustProxyIPHeaders(false)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			SetTrustProxyIPHeaders(c.trust)
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "10.42.0.7:51234"
			for k, v := range c.hdr {
				r.Header.Set(k, v)
			}
			if got := clientIP(r); got != c.want {
				t.Errorf("clientIP = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAllowAndExceeded(t *testing.T) {
	rl := NewIPRateLimiter(2, time.Minute)
	if rl.Exceeded("k") {
		t.Error("unknown key is not exceeded")
	}
	rl.Allow("k")
	if rl.Exceeded("k") {
		t.Error("one of two used")
	}
	rl.Allow("k")
	if !rl.Exceeded("k") || rl.Allow("k") {
		t.Error("limit reached")
	}
	if rl.Exceeded("other") {
		t.Error("keys are independent")
	}
}

func TestRefund(t *testing.T) {
	rl := NewIPRateLimiter(2, time.Minute)
	rl.Allow("k")
	rl.Allow("k")
	if rl.Allow("k") {
		t.Fatal("third request must be refused")
	}
	rl.Refund("k")
	if !rl.Allow("k") {
		t.Fatal("a refunded request frees one slot")
	}
	rl.Refund("unknown") // must not panic or go negative
}
