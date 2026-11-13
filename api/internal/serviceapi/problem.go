package serviceapi

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"
)

// Fehlercodes (maschinenlesbar, Teil des Vertrags).
const (
	CodeUnauthorized        = "unauthorized"
	CodeForbidden           = "forbidden"
	CodeNotFound            = "not_found"
	CodeValidationFailed    = "validation_failed"
	CodeIdempotencyConflict = "idempotency_conflict"
	CodeOverlap             = "overlap"
	CodeDataGaps            = "data_gaps"
	CodeNoReadings          = "no_readings"
	CodeInvalidState        = "invalid_state"
	CodeRateLimited         = "rate_limited"
	CodePayloadTooLarge     = "payload_too_large"
	CodeConflict            = "conflict"
	CodeInternal            = "internal"
)

// FieldError beschreibt einen Feldfehler bei validation_failed.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Problem ist das einheitliche Fehlerformat (application/problem+json, angelehnt an RFC 9457).
type Problem struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Code      string       `json:"code"`
	Detail    string       `json:"detail,omitempty"`
	Errors    []FieldError `json:"errors,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
	// Extra trägt codespezifische Zusatzfelder (z. B. missing_days bei data_gaps).
	Extra map[string]any `json:"extra,omitempty"`
}

const problemTypeBase = "https://docs.invalid/errors/"

// WriteProblem schreibt einen Fehler im Problem-Format.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, code, title, detail string) {
	writeProblem(w, r, Problem{Status: status, Code: code, Title: title, Detail: detail})
}

// WriteValidation schreibt einen 422 mit Feldfehlern.
func WriteValidation(w http.ResponseWriter, r *http.Request, errs []FieldError) {
	writeProblem(w, r, Problem{
		Status: http.StatusUnprocessableEntity, Code: CodeValidationFailed,
		Title: "Validierung fehlgeschlagen", Errors: errs,
	})
}

func writeProblem(w http.ResponseWriter, r *http.Request, p Problem) {
	p.Type = problemTypeBase + p.Code
	if r != nil {
		p.RequestID = middleware.GetReqID(r.Context())
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// writeJSON schreibt eine JSON-Antwort mit dem angegebenen Status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
