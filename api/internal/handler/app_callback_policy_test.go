package handler

import (
	"net/netip"
	"testing"
)

func TestAppCallbackPolicy(t *testing.T) {
	strict, _ := ParseAppCallbackPolicy("")
	cluster, err := ParseAppCallbackPolicy(" gruenlicht-api.app.svc.cluster.local , host.docker.internal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAppCallbackPolicy("http://x"); err == nil {
		t.Error("scheme in allow list must be rejected")
	}
	okStrict := map[string]string{
		"":                        "",
		"https://api.example.at/": "https://api.example.at",
		"https://203.0.113.10":    "https://203.0.113.10",
	}
	for in, want := range okStrict {
		if got, err := strict.CheckURL(in); err != nil || got != want {
			t.Errorf("strict %q → %q, %v", in, got, err)
		}
	}
	badStrict := []string{
		"http://api.example.at", "https://127.0.0.1:3000", "https://10.0.0.5", "https://169.254.169.254/latest",
		"https://[::1]/", "https://[fd00::1]/", "https://100.64.1.1", "https://localhost:8080", "https://a.localhost",
		"https://192.168.1.10", "http://gruenlicht-api.app.svc.cluster.local:3000",
		"ftp://x", "https://u:p@x.at", "https://x.at/?a=1", "https://x.at/#f", "/relative",
	}
	for _, s := range badStrict {
		if _, err := strict.CheckURL(s); err == nil {
			t.Errorf("strict: %q must be rejected", s)
		}
	}
	if got, err := cluster.CheckURL("http://gruenlicht-api.app.svc.cluster.local:3000/"); err != nil || got != "http://gruenlicht-api.app.svc.cluster.local:3000" {
		t.Errorf("allow-listed http host: %q, %v", got, err)
	}
	if _, err := cluster.CheckURL("http://other.svc.cluster.local"); err == nil {
		t.Error("http for a host outside the list must be rejected")
	}
	if err := strict.dialAllowed("api.example.at", "10.1.2.3:443"); err == nil {
		t.Error("a public host name resolving to a private address must not be dialed")
	}
	if err := strict.dialAllowed("api.example.at", "203.0.113.10:443"); err != nil {
		t.Errorf("public address: %v", err)
	}
	if err := cluster.dialAllowed("host.docker.internal", "192.168.65.254:8080"); err != nil {
		t.Errorf("allow-listed host may use a private address: %v", err)
	}
	if isPublicAddr(netip.MustParseAddr("::ffff:127.0.0.1")) {
		t.Error("IPv4-mapped loopback is not public")
	}
}
