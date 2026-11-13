package handler

// App-Schnittstelle Stufe 1, öffentliche Endpunkte (ohne Login). Die Web-Oberfläche
// reicht sie unter dem Portal-Host weiter:
//
//   /app/pair?t=…                            Ausweichseite (Web), Daten aus GET /api/v1/public/app/info
//   /.well-known/apple-app-site-association  ← GET /api/v1/public/app/apple-app-site-association
//   /.well-known/assetlinks.json             ← GET /api/v1/public/app/assetlinks.json
//   /app/invoices/{id}/pdf?exp=&sig=         ← GET /api/v1/public/app/invoices/{id}/pdf
//
// Die .well-known-Dateien gibt es nur mit APP_IOS_APP_IDS bzw. APP_ANDROID_PACKAGES.
// Der PDF-Link ist eine kurzlebige Berechtigung: sig = hex(HMAC-SHA256(
// APP_INVOICE_URL_SIGNING_KEY, "{id}|{exp}")), exp in Unix-Sekunden; jeder Fehler ergibt 404.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

const appInvoiceURLTTL = 120 * time.Second

// SetAppInvoicePDFLimit sets the per-invoice limit of the public PDF link.
func (h *MemberPortalHandler) SetAppInvoicePDFLimit(l appKeyLimiter) { h.appInvoicePDFLimit = l }

// GetAppInfo handles GET /api/v1/public/app/info?host= → data for the /app/pair fallback
// page. link_host is the given host only if it is a registered domain of an organization
// (organization_domains), so a forged Host header cannot send the token elsewhere;
// otherwise it is empty and the page shows no "open in app" link.
func (h *MemberPortalHandler) GetAppInfo(w http.ResponseWriter, r *http.Request) {
	cfg := h.appConnect
	if !cfg.Enabled {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	pkg := ""
	if len(cfg.AndroidApps) > 0 {
		pkg = cfg.AndroidApps[0].Package
	}
	linkHost := ""
	if host := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("host"))); host != "" && reLinkHost.MatchString(host) && h.orgRepo != nil {
		if _, err := h.orgRepo.GetOrgIDByHost(r.Context(), host); err == nil {
			linkHost = host
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, map[string]string{
		"display_name":    cfg.DisplayName,
		"ios_url":         cfg.IOSURL,
		"android_url":     cfg.AndroidURL,
		"android_package": pkg,
		"link_host":       linkHost,
	})
}

var reLinkHost = regexp.MustCompile(`^[a-z0-9.-]{1,253}(:[0-9]{1,5})?$`)

// GetAppleAppSiteAssociation handles GET /api/v1/public/app/apple-app-site-association.
func (h *MemberPortalHandler) GetAppleAppSiteAssociation(w http.ResponseWriter, r *http.Request) {
	if !h.appConnect.Enabled || len(h.appConnect.IOSAppIDs) == 0 {
		http.NotFound(w, r)
		return
	}
	writePublicJSON(w, appleAppSiteAssociation(h.appConnect.IOSAppIDs))
}

func appleAppSiteAssociation(ids []string) any {
	type detail struct {
		AppID string   `json:"appID"`
		Paths []string `json:"paths"`
	}
	details := make([]detail, 0, len(ids))
	for _, id := range ids {
		details = append(details, detail{AppID: id, Paths: []string{"/app/pair", "/app/pair/*"}})
	}
	return map[string]any{"applinks": map[string]any{"apps": []string{}, "details": details}}
}

// GetAssetLinks handles GET /api/v1/public/app/assetlinks.json.
func (h *MemberPortalHandler) GetAssetLinks(w http.ResponseWriter, r *http.Request) {
	if !h.appConnect.Enabled || len(h.appConnect.AndroidApps) == 0 {
		http.NotFound(w, r)
		return
	}
	writePublicJSON(w, assetLinks(h.appConnect.AndroidApps))
}

func assetLinks(apps []AndroidApp) any {
	type target struct {
		Namespace    string   `json:"namespace"`
		PackageName  string   `json:"package_name"`
		Fingerprints []string `json:"sha256_cert_fingerprints"`
	}
	type statement struct {
		Relation []string `json:"relation"`
		Target   target   `json:"target"`
	}
	out := make([]statement, 0, len(apps))
	for _, a := range apps {
		out = append(out, statement{
			Relation: []string{"delegate_permission/common.handle_all_urls"},
			Target:   target{Namespace: "android_app", PackageName: a.Package, Fingerprints: a.Fingerprints},
		})
	}
	return out
}

func writePublicJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_ = json.NewEncoder(w).Encode(v)
}

// invoiceURLSignature returns hex(HMAC-SHA256(key, "<id>|<exp>")).
func invoiceURLSignature(key, id string, exp int64) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(id + "|" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// verifyInvoiceURL checks signature (constant time) and expiry.
func verifyInvoiceURL(key, id, expStr, sig string, now time.Time) bool {
	if key == "" || id == "" || expStr == "" || sig == "" {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || strconv.FormatInt(exp, 10) != expStr {
		return false
	}
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(invoiceURLSignature(key, id, exp))) {
		return false
	}
	return now.Unix() <= exp
}

// signedInvoiceURL builds <scheme>://<portal host>/app/invoices/<id>/pdf?exp=&sig=.
func signedInvoiceURL(portalBaseURL, key string, id uuid.UUID, now time.Time) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(portalBaseURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || key == "" {
		return "", false
	}
	exp := now.Add(appInvoiceURLTTL).Unix()
	return u.Scheme + "://" + u.Host + "/app/invoices/" + id.String() + "/pdf?exp=" +
		strconv.FormatInt(exp, 10) + "&sig=" + invoiceURLSignature(key, id.String(), exp), true
}

// appInvoiceServable reports whether an invoice may be handed out through an app link:
// with PDF, neither draft nor cancelled (same rule as the portal's invoice list).
func appInvoiceServable(inv *domain.Invoice) bool {
	return inv != nil && inv.PdfPath != "" && inv.Status != "draft" && inv.Status != "cancelled"
}

// appInvoiceFilename is the download name, as in the portal: Rechnung_<first 8 of id>.pdf.
func appInvoiceFilename(id uuid.UUID) string {
	return "Rechnung_" + id.String()[:8] + ".pdf"
}

// GetAppInvoicePDF handles GET /api/v1/public/app/invoices/{id}/pdf?exp=&sig=.
// Signature and expiry authorize the call (the URL was issued for the member's own
// invoice). At delivery the invoice must still be servable (not cancelled or deleted) and
// belong to an organization with an active app backend. 30 calls per minute and invoice.
// Every failure is a plain 404 (429 above the limit).
func (h *MemberPortalHandler) GetAppInvoicePDF(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	q := r.URL.Query()
	if !h.appConnect.Enabled || !verifyInvoiceURL(h.appConnect.InvoiceURLKey, id, q.Get("exp"), q.Get("sig"), time.Now()) {
		http.NotFound(w, r)
		return
	}
	invID, err := uuid.Parse(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if h.appInvoicePDFLimit != nil && !h.appInvoicePDFLimit.Allow(invID.String()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	inv, err := h.invoiceRepo.GetByID(r.Context(), invID)
	if err != nil || !appInvoiceServable(inv) {
		http.NotFound(w, r)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), inv.EegID)
	if err != nil || !h.appBackendAvailable(r.Context(), eeg) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(inv.PdfPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+appInvoiceFilename(invID)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	_, _ = io.Copy(w, f)
}
