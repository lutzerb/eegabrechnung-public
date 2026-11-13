package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const testFP = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"

func TestParseIOSAndAndroid(t *testing.T) {
	ids, err := parseIOSAppIDs(" ABCDE12345.at.example.app , ")
	if err != nil || len(ids) != 1 || ids[0] != "ABCDE12345.at.example.app" {
		t.Errorf("ios = %v, %v", ids, err)
	}
	if _, err := parseIOSAppIDs("at.example.app"); err == nil {
		t.Error("missing team id must fail")
	}
	apps, err := parseAndroidApps("at.example.app=" + strings.ToLower(testFP) + "|" + testFP + ",eu.other.app=" + testFP)
	if err != nil || len(apps) != 2 || len(apps[0].Fingerprints) != 2 || apps[0].Fingerprints[0] != testFP {
		t.Errorf("android = %+v, %v", apps, err)
	}
	for _, bad := range []string{"at.example.app", "at.example.app=", "noDot=" + testFP, "at.example.app=AA:BB"} {
		if _, err := parseAndroidApps(bad); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestWellKnownShapes(t *testing.T) {
	b, _ := json.Marshal(appleAppSiteAssociation([]string{"ABCDE12345.at.example.app"}))
	if string(b) != `{"applinks":{"apps":[],"details":[{"appID":"ABCDE12345.at.example.app","paths":["/app/pair","/app/pair/*"]}]}}` {
		t.Errorf("aasa = %s", b)
	}
	b, _ = json.Marshal(assetLinks([]AndroidApp{{Package: "at.example.app", Fingerprints: []string{testFP}}}))
	if !strings.Contains(string(b), `"relation":["delegate_permission/common.handle_all_urls"]`) ||
		!strings.Contains(string(b), `"package_name":"at.example.app"`) || !strings.Contains(string(b), testFP) {
		t.Errorf("assetlinks = %s", b)
	}
}

func TestSignedInvoiceURL(t *testing.T) {
	key := strings.Repeat("k", 32)
	id := uuid.New()
	now := time.Unix(1_800_000_000, 0)
	link, ok := signedInvoiceURL("https://portal.example.at/x", key, id, now)
	if !ok {
		t.Fatal("no link")
	}
	u, _ := url.Parse(link)
	if u.Host != "portal.example.at" || u.Path != "/app/invoices/"+id.String()+"/pdf" {
		t.Errorf("link = %s", link)
	}
	exp, sig := u.Query().Get("exp"), u.Query().Get("sig")
	if exp != "1800000120" {
		t.Errorf("exp = %s", exp)
	}
	if !verifyInvoiceURL(key, id.String(), exp, sig, now) || !verifyInvoiceURL(key, id.String(), exp, strings.ToUpper(sig), now.Add(120*time.Second)) {
		t.Error("valid link must verify")
	}
	cases := []struct {
		key, id, exp, sig string
		now               time.Time
	}{
		{key, id.String(), exp, sig, now.Add(121 * time.Second)},
		{key, uuid.NewString(), exp, sig, now},
		{key, id.String(), "1800000121", sig, now},
		{key, id.String(), "01800000120", sig, now},
		{"other-key-other-key-other-key-xx", id.String(), exp, sig, now},
		{"", id.String(), exp, sig, now},
	}
	for i, c := range cases {
		if verifyInvoiceURL(c.key, c.id, c.exp, c.sig, c.now) {
			t.Errorf("case %d must fail", i)
		}
	}
	// gleiche Signatur wie im Fork: hex(HMAC-SHA256(key, "<id>|<exp>"))
	if len(invoiceURLSignature("k", "id", 5)) != 64 {
		t.Error("signature must be 64 hex chars")
	}
	if _, ok := signedInvoiceURL("", key, id, now); ok {
		t.Error("no portal address must fail")
	}
}

func TestAppCallbacks(t *testing.T) {
	var gotAuth, gotSvc, gotPath string
	mode := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotSvc, gotPath = r.Header.Get("Authorization"), r.Header.Get("X-Service-Token"), r.URL.RequestURI()
		switch {
		case r.URL.Path == "/elsewhere":
			t.Error("redirect must not be followed")
		case mode == "redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case mode == "null":
			w.Write([]byte(`null`))
		case mode == "html":
			w.Write([]byte(`<html>login</html>`))
		case mode == "401":
			w.WriteHeader(http.StatusUnauthorized)
		case strings.HasPrefix(r.URL.Path, "/internal/pairings") && r.Method == http.MethodGet:
			w.Write([]byte(`[{"id":17,"pairingCode":"12-34-56","deviceLabel":"iPhone","requestedAt":"2026-11-03T10:00:00Z"},{"id":"abc","pairingCode":"","deviceLabel":"","requestedAt":""}]`))
		case strings.HasPrefix(r.URL.Path, "/internal/sessions") && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	local, _ := ParseAppCallbackPolicy("127.0.0.1")
	client := newAppCallbackClient(local)
	ctx := context.Background()
	cb := &repository.AppBackendCallback{BaseURL: srv.URL + "/", Token: "cb-token"}
	items, err := callbackPairings(ctx, client, cb, "member-1")
	if err != nil || len(items) != 2 || items[0].ID != "17" || items[0].PairingCode != "12-34-56" || items[1].ID != "abc" {
		t.Fatalf("pairings = %+v, %v", items, err)
	}
	if gotAuth != "Bearer cb-token" || gotSvc != "cb-token" || gotPath != "/internal/pairings?member_ref=member-1" {
		t.Errorf("request auth=%q svc=%q path=%q", gotAuth, gotSvc, gotPath)
	}
	if _, err := callbackDevices(ctx, client, cb, "member-1"); err != errCallbackUnavailable {
		t.Errorf("5xx must be unavailable, got %v", err)
	}
	st, err := appCallback(ctx, client, cb, http.MethodPost, "/internal/pairings/17/confirm?member_ref=member-1", nil)
	if err != nil || st != http.StatusNoContent || gotPath != "/internal/pairings/17/confirm?member_ref=member-1" {
		t.Errorf("confirm = %d, %v, %q", st, err, gotPath)
	}
	for _, m := range []string{"redirect", "null", "html", "401"} {
		mode = m
		if _, err := callbackPairings(ctx, client, cb, "member-1"); err != errCallbackRejected {
			t.Errorf("%s must be rejected (502), got %v", m, err)
		}
	}
	mode = ""
	down := &repository.AppBackendCallback{BaseURL: "http://127.0.0.1:1", Token: "x"}
	if _, err := callbackPairings(ctx, client, down, "m"); err != errCallbackUnavailable {
		t.Errorf("unreachable must be unavailable, got %v", err)
	}
	// Ohne Freigabe verbindet sich der Client nicht mit einer lokalen Adresse.
	strict := newAppCallbackClient(AppCallbackPolicy{})
	gotPath = ""
	if _, err := callbackPairings(ctx, strict, cb, "member-1"); err != errCallbackUnavailable || gotPath != "" {
		t.Errorf("strict policy must not dial 127.0.0.1, got %v, %q", err, gotPath)
	}
}

func TestAppDeviceMail(t *testing.T) {
	at := time.Date(2026, 11, 3, 10, 15, 0, 0, time.UTC)
	s, b := appDeviceMail("EEG Test", "Hans Muster", "Pixel 9", "https://portal.example.at/portal", "Ihr EEG-Team", true, at)
	if s != "Neues Gerät mit Ihrem Mitgliederkonto verbunden" || !strings.Contains(b, "Gerät: Pixel 9") ||
		!strings.Contains(b, "03.11.2026, 11:15 Uhr") || !strings.Contains(b, "„App verbinden“.\n\nhttps://portal.example.at/portal") ||
		!strings.Contains(b, "nie am Telefon") || !strings.HasSuffix(b, "Ihr EEG-Team") {
		t.Errorf("connected mail:\n%s\n%s", s, b)
	}
	s, b = appDeviceMail("EEG Test", "", "", "", "Team", false, at)
	if s != "Gerät von Ihrem Mitgliederkonto getrennt" || !strings.Contains(b, "Unbekanntes Gerät") ||
		!strings.Contains(b, "Sehr geehrte/r Mitglied") || strings.Contains(b, "/portal") {
		t.Errorf("revoked mail without portal address:\n%s\n%s", s, b)
	}
	if u := portalLoginURL("https://portal.example.at/x"); u != "https://portal.example.at/portal" {
		t.Errorf("portal url = %q", u)
	}
	for _, base := range []string{"", "portal.example.at", "ftp://x"} {
		if u := portalLoginURL(base); u != "" {
			t.Errorf("portalLoginURL(%q) = %q, want empty", base, u)
		}
	}
}

func TestAppInvoiceServable(t *testing.T) {
	for st, want := range map[string]bool{"sent": true, "paid": true, "finalized": true, "draft": false, "cancelled": false} {
		if got := appInvoiceServable(&domain.Invoice{PdfPath: "/x.pdf", Status: st}); got != want {
			t.Errorf("status %s: %v", st, got)
		}
	}
	if appInvoiceServable(&domain.Invoice{Status: "sent"}) || appInvoiceServable(nil) {
		t.Error("without PDF or invoice nothing is served")
	}
	id := uuid.MustParse("12345678-aaaa-bbbb-cccc-1234567890ab")
	if f := appInvoiceFilename(id); f != "Rechnung_12345678.pdf" {
		t.Errorf("filename = %q", f)
	}
}

func TestParseAppDisplayName(t *testing.T) {
	if n, err := parseAppDisplayName("  Meine EEG "); err != nil || n != "Meine EEG" {
		t.Errorf("name = %q, %v", n, err)
	}
	for _, bad := range []string{"<b>x</b>", "A & B", "it's", "a\tb", strings.Repeat("x", 61)} {
		if _, err := parseAppDisplayName(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
	env := map[string]string{"APP_DISPLAY_NAME": "<x>"}
	if _, err := LoadAppConnectConfig(func(k string) string { return env[k] }); err == nil {
		t.Error("an invalid display name is reported even while the interface is off")
	}
}
