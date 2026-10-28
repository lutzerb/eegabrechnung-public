package middleware

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

// ipRateLimiter is a simple fixed-window per-IP rate limiter.
// Memory: entries for IPs not seen in the last window are cleaned up periodically.
type ipRateLimiter struct {
	mu       sync.Mutex
	visitors map[string]*windowEntry
	limit    int
	window   time.Duration
}

type windowEntry struct {
	count     int
	windowEnd time.Time
}

// NewIPRateLimiter creates a limiter allowing up to limit requests per window per IP.
func NewIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	rl := &ipRateLimiter{
		visitors: make(map[string]*windowEntry),
		limit:    limit,
		window:   window,
	}
	go rl.cleanup()
	return rl
}

func (rl *ipRateLimiter) allow(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	e, ok := rl.visitors[ip]
	if !ok || time.Now().After(e.windowEnd) {
		rl.visitors[ip] = &windowEntry{count: 1, windowEnd: time.Now().Add(rl.window)}
		return true
	}
	if e.count >= rl.limit {
		return false
	}
	e.count++
	return true
}

// cleanup removes stale entries every 10 minutes to prevent unbounded growth.
func (rl *ipRateLimiter) cleanup() {
	ticker := time.NewTicker(10 * time.Minute)
	for range ticker.C {
		now := time.Now()
		rl.mu.Lock()
		for ip, e := range rl.visitors {
			if now.After(e.windowEnd) {
				delete(rl.visitors, ip)
			}
		}
		rl.mu.Unlock()
	}
}

// Middleware returns an http.Handler that rate-limits by client IP.
// With Cloudflare Tunnel, the real client IP is in CF-Connecting-IP.
func (rl *ipRateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if !rl.allow(ip) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":"rate limit exceeded"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// trustProxyIPHeaders enables X-Real-IP / X-Forwarded-For in clientIP. Off by default: those
// headers are only trustworthy if EVERY request reaches the API through a reverse proxy that
// overwrites them (e.g. ingress-nginx). Where the API port is also reachable directly, a client
// could forge them and sidestep the rate limits. See TRUST_PROXY_IP_HEADERS in CLAUDE.md.
var trustProxyIPHeaders bool

// SetTrustProxyIPHeaders switches the proxy-header evaluation in clientIP on or off.
func SetTrustProxyIPHeaders(v bool) { trustProxyIPHeaders = v }

// clientIP extracts the client IP used as the rate-limit key.
//
// Order: CF-Connecting-IP (Cloudflare Tunnel); with TRUST_PROXY_IP_HEADERS also X-Real-IP and
// the LAST entry of X-Forwarded-For (nginx appends to a client-supplied list, so only the last
// entry is trustworthy — the first is freely choosable); finally RemoteAddr.
//
// Without those headers every call coming through the Next.js proxy shows up with the web
// container's IP, i.e. one shared bucket for all visitors.
func clientIP(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return strings.TrimSpace(ip)
	}
	if trustProxyIPHeaders {
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if i := strings.LastIndex(xff, ","); i != -1 {
				xff = xff[i+1:]
			}
			if ip := strings.TrimSpace(xff); ip != "" {
				return ip
			}
		}
	}
	// Strip port from RemoteAddr
	addr := r.RemoteAddr
	if i := strings.LastIndex(addr, ":"); i != -1 {
		return addr[:i]
	}
	return addr
}
