package auth

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// DemoOrganizationID is the fixed ID of the demo organization (see scripts/reset-demo.sql).
// The demo login ships with a publicly known password, so everything in this organization is
// treated as untrusted: DemoGuard restricts what such a session may change.
var DemoOrganizationID = uuid.MustParse("00000000-0000-0000-0000-000000000002")

// demoWritable lists the only write endpoints (POST/PUT/PATCH/DELETE) a demo session may call.
// Allow-list on purpose: a new route is blocked for the demo organization until it is added here.
// Deliberately absent: EEG create/update/delete (SMTP/IMAP hosts, is_demo), restore/backup,
// uploads (logo, documents, imports, Belege, CAMT), communications, EDA, portal extensions,
// app backends, user administration, Now-Cast and every other settings endpoint.
var demoWritable = regexp.MustCompile(
	`^/api/v1/eegs/[0-9a-fA-F-]{36}/(members|meter-points|tariffs|billing/runs?|invoices|participations|onboarding|referrals|ea/(buchungen|konten|uva))(/|$)`)

// DemoGuard rejects state-changing requests of the demo organization unless they match
// demoWritable. Reads are unaffected. Must run after Middleware (needs the claims).
func DemoGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFromContext(r.Context())
		if claims == nil || claims.OrganizationID != DemoOrganizationID {
			next.ServeHTTP(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			// Backups contain everything of an EEG; not needed for a demo.
			if strings.HasSuffix(r.URL.Path, "/backup") {
				break
			}
			next.ServeHTTP(w, r)
			return
		default:
			// Same path chi routes on, so the pattern cannot match something else than what is served.
			p := r.URL.RawPath
			if p == "" {
				p = r.URL.Path
			}
			if !strings.Contains(p, "..") && !strings.Contains(p, "%") && demoWritable.MatchString(p) {
				next.ServeHTTP(w, r)
				return
			}
		}
		http.Error(w, `{"error":"Diese Aktion ist im Demo-Modus deaktiviert"}`, http.StatusForbidden)
	})
}
