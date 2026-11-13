package handler

// Rückruf-Adressen der App-Backends. Der Kern ruft diese Adressen mit dem Rückruf-Schlüssel
// auf; ohne Einschränkung wäre das ein Weg in interne Netze (SSRF) samt Schlüssel.
//
// Standard: nur https und nur öffentliche Adressen. Hosts in APP_CALLBACK_ALLOWED_HOSTS
// (kommagetrennt, z. B. der Cluster-Dienst des Backends) dürfen zusätzlich http verwenden
// und auf private Adressen zeigen. Geprüft wird beim Speichern (IP-Literale) und beim
// Aufruf (aufgelöste Adresse, siehe Rückruf-Client).

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

const envAppCallbackAllowedHosts = "APP_CALLBACK_ALLOWED_HOSTS"

// AppCallbackPolicy decides which callback URLs and target addresses are allowed.
type AppCallbackPolicy struct {
	allowed map[string]bool
}

// ParseAppCallbackPolicy reads the comma-separated host list of APP_CALLBACK_ALLOWED_HOSTS.
func ParseAppCallbackPolicy(list string) (AppCallbackPolicy, error) {
	p := AppCallbackPolicy{allowed: map[string]bool{}}
	for _, h := range strings.Split(list, ",") {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		if strings.ContainsAny(h, "/:@ ") {
			return AppCallbackPolicy{allowed: map[string]bool{}}, errors.New(envAppCallbackAllowedHosts + ": host names only (no scheme, port or path)")
		}
		p.allowed[h] = true
	}
	return p, nil
}

// HostAllowed reports whether a host is on the allow list (http and private addresses ok).
func (p AppCallbackPolicy) HostAllowed(host string) bool {
	return p.allowed[strings.ToLower(strings.TrimSuffix(host, "."))]
}

// isPublicAddr reports whether an IP address is globally routable: not loopback, private,
// link-local (incl. 169.254.169.254), CGNAT, unique-local, multicast or unspecified.
func isPublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, pfx := range nonPublicPrefixes {
		if pfx.Contains(a) {
			return false
		}
	}
	return true
}

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
}

// CheckURL normalizes a callback base URL ("" stays "") and applies the policy: absolute,
// without user info, query or fragment; https, or http for an allow-listed host; no IP
// literal outside the public range unless allow-listed; no "localhost".
func (p AppCallbackPolicy) CheckURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if len(s) > 500 {
		return "", errors.New("callback_base_url is too long")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("callback_base_url must be an absolute http(s) URL without query")
	}
	host := u.Hostname()
	if p.HostAllowed(host) {
		return strings.TrimRight(s, "/"), nil
	}
	if u.Scheme != "https" {
		return "", errors.New("callback_base_url must use https (http only for hosts in " + envAppCallbackAllowedHosts + ")")
	}
	if a, err := netip.ParseAddr(host); err == nil && !isPublicAddr(a) {
		return "", errors.New("callback_base_url must not point to a private or local address")
	}
	if h := strings.ToLower(strings.TrimSuffix(host, ".")); h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return "", errors.New("callback_base_url must not point to a private or local address")
	}
	return strings.TrimRight(s, "/"), nil
}

// dialAllowed checks the address a callback connection actually goes to (after DNS), so a
// host name cannot be pointed at an internal address later. Allow-listed hosts skip it.
func (p AppCallbackPolicy) dialAllowed(host, address string) error {
	if p.HostAllowed(host) {
		return nil
	}
	h, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	a, err := netip.ParseAddr(h)
	if err != nil || !isPublicAddr(a) {
		return errors.New("callback target address not allowed: " + h)
	}
	return nil
}
