package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func TestNormalizePortalExtensionURL(t *testing.T) {
	ok := []string{"https://chat.example.at/", " https://example.at/x?y=1 ", "HTTPS://example.at"}
	for _, s := range ok {
		if _, valid := normalizePortalExtensionURL(s); !valid {
			t.Errorf("%q should be valid", s)
		}
	}
	bad := []string{"", "http://example.at", "javascript:alert(1)", "https://", "https://user:pw@example.at/",
		"https://example.at/a b", "/relative", "https://" + strings.Repeat("a", 500) + ".at"}
	for _, s := range bad {
		if _, valid := normalizePortalExtensionURL(s); valid {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestPortalExtensionOrigin(t *testing.T) {
	if got := portalExtensionOrigin("https://Chat.Example.at:8443/app?x=1"); got != "https://chat.example.at:8443" {
		t.Errorf("origin = %q", got)
	}
}

func TestNormalizePortalExtensionTitle(t *testing.T) {
	if v, ok := normalizePortalExtensionTitle("  EEG-Assistent "); !ok || v != "EEG-Assistent" {
		t.Errorf("title = %q, %v", v, ok)
	}
	for _, s := range []string{"", "   ", strings.Repeat("ä", 41), "a\nb"} {
		if _, ok := normalizePortalExtensionTitle(s); ok {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestNormalizePortalExtensionMembers(t *testing.T) {
	if v, ok := normalizePortalExtensionMembers(nil); !ok || v != nil {
		t.Errorf("nil = %v, %v", v, ok)
	}
	v, ok := normalizePortalExtensionMembers([]string{" 0001", "0002", "0001", ""})
	if !ok || len(v) != 2 || v[0] != "0001" || v[1] != "0002" {
		t.Errorf("list = %v, %v", v, ok)
	}
	if _, ok := normalizePortalExtensionMembers([]string{" ", ""}); ok {
		t.Error("empty list must be rejected")
	}
	if _, ok := normalizePortalExtensionMembers([]string{strings.Repeat("9", 33)}); ok {
		t.Error("too long member number must be rejected")
	}
}

func TestPortalExtensionVisible(t *testing.T) {
	all := repository.PortalExtension{Enabled: true}
	some := repository.PortalExtension{Enabled: true, MemberNumbers: []string{"0001", "m-7"}}
	off := repository.PortalExtension{Enabled: false}
	if !portalExtensionVisible(all, "0042", "ACTIVE") || !portalExtensionVisible(all, "", "ACTIVE") {
		t.Error("released for all members")
	}
	if !portalExtensionVisible(some, " 0001 ", "ACTIVE") || portalExtensionVisible(some, "0002", "ACTIVE") ||
		portalExtensionVisible(some, "", "ACTIVE") {
		t.Error("released for selected members only")
	}
	if !portalExtensionVisible(some, "001", "ACTIVE") || !portalExtensionVisible(some, "1", "ACTIVE") ||
		!portalExtensionVisible(some, "M-7", "ACTIVE") {
		t.Error("member numbers compare without leading zeros and case-insensitively")
	}
	if portalExtensionVisible(off, "0001", "ACTIVE") {
		t.Error("disabled extension must be hidden")
	}
	if portalExtensionVisible(all, "0001", "INACTIVE") {
		t.Error("members who left must not see extensions")
	}
	for _, st := range []string{"NEW", "REGISTERED"} {
		if !portalExtensionVisible(all, "0001", st) {
			t.Errorf("member with status %q may log into the portal and sees extensions", st)
		}
	}
}

func TestUnknownPortalExtensionMembers(t *testing.T) {
	got := unknownPortalExtensionMembers([]string{"001", "0002", "X9"}, []string{"0001", "x9"})
	if len(got) != 1 || got[0] != "0002" {
		t.Errorf("unknown = %v", got)
	}
}

func TestPortalHostAndSameHost(t *testing.T) {
	if h := portalHost("https://Portal.Example.at/"); h != "portal.example.at" {
		t.Errorf("host = %q", h)
	}
	for _, s := range []string{"", "portal.example.at", "ftp://portal.example.at"} {
		if h := portalHost(s); h != "" {
			t.Errorf("portalHost(%q) = %q, want empty", s, h)
		}
	}
	if !samePortalHost("https://PORTAL.example.at:8443/x", "https://portal.example.at") {
		t.Error("same host must be detected")
	}
	if samePortalHost("https://chat.example.at/", "https://portal.example.at") || samePortalHost("https://x.at/", "") {
		t.Error("other host or unset portal is not the same host")
	}
}

func TestDecodePortalExtensionBody(t *testing.T) {
	req := func(body string) *http.Request {
		return httptest.NewRequest("PUT", "/", strings.NewReader(body))
	}
	if _, msg := decodePortalExtensionBody(req(`{"title":"A"}`), nil); msg == "" {
		t.Error("create without url must fail")
	}
	c, msg := decodePortalExtensionBody(req(`{"title":"A","url":"https://a.at/"}`), nil)
	if msg != "" || !c.Enabled || c.MemberNumbers != nil || c.SortOrder != 0 {
		t.Errorf("create defaults = %+v, %q", c, msg)
	}
	cur := &repository.PortalExtension{Title: "A", URL: "https://a.at/", MemberNumbers: []string{"0001"}, SortOrder: 5, Enabled: true}
	u, msg := decodePortalExtensionBody(req(`{"title":"B"}`), cur)
	if msg != "" || u.Title != "B" || len(u.MemberNumbers) != 1 || u.SortOrder != 5 || !u.Enabled || u.URL != cur.URL {
		t.Errorf("omitted fields must stay unchanged: %+v, %q", u, msg)
	}
	u, msg = decodePortalExtensionBody(req(`{"member_numbers":null}`), cur)
	if msg != "" || u.MemberNumbers != nil {
		t.Errorf("explicit null releases for all: %+v, %q", u, msg)
	}
	u, msg = decodePortalExtensionBody(req(`{"member_numbers":["0002"],"sort_order":0,"enabled":false}`), cur)
	if msg != "" || len(u.MemberNumbers) != 1 || u.MemberNumbers[0] != "0002" || u.SortOrder != 0 || u.Enabled {
		t.Errorf("update = %+v, %q", u, msg)
	}
	if _, msg := decodePortalExtensionBody(req(`{"member_numbers":"0002"}`), cur); msg == "" {
		t.Error("member_numbers as string must fail")
	}
	if cur.Title != "A" || len(cur.MemberNumbers) != 1 {
		t.Error("current extension must not be modified")
	}
}

func TestSignPortalExtensionToken(t *testing.T) {
	secret, err := newPortalExtensionSecret()
	if err != nil || len(secret) < 40 {
		t.Fatalf("secret = %q, %v", secret, err)
	}
	ext, member, eeg := uuid.New(), uuid.New(), uuid.New()
	now := time.Now()
	tok, err := signPortalExtensionToken(secret, "portal.example.at", ext, member, eeg, "0001", now)
	if err != nil {
		t.Fatal(err)
	}
	var c portalExtensionClaims
	_, err = jwt.ParseWithClaims(tok, &c, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithAudience(ext.String()), jwt.WithIssuer("portal.example.at"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if c.Subject != member.String() || c.EegID != eeg.String() || c.MemberNo != "0001" || c.ID == "" {
		t.Errorf("claims = %+v", c)
	}
	if d := c.ExpiresAt.Sub(c.IssuedAt.Time); d != 5*time.Minute {
		t.Errorf("ttl = %v", d)
	}
	if strings.Contains(tok, "@") {
		t.Error("token must not carry a mail address")
	}
	if _, err := jwt.Parse(tok, func(*jwt.Token) (any, error) { return []byte("other"), nil }); err == nil {
		t.Error("wrong key must not verify")
	}
	if _, err := signPortalExtensionToken("", "x", ext, member, eeg, "0001", now); err == nil {
		t.Error("empty secret must fail")
	}
}
