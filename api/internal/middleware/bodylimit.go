package middleware

import (
	"net/http"
	"strings"
)

// LimitBody caps request bodies of everything except multipart uploads (those are capped per
// handler, with their own limits) at n bytes. Reading past the cap fails with
// *http.MaxBytesError, which the JSON decoders surface as a 400.
func LimitBody(n int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
			next.ServeHTTP(w, r)
		})
	}
}
