package serviceapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// DecodeJSON liest einen JSON-Body strikt (unbekannte Felder → 422). Bei Fehlern wird die Antwort
// geschrieben und false geliefert.
func DecodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		switch {
		case errors.As(err, &mbe):
			WriteProblem(w, r, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Anfrage zu groß", "")
		case errors.As(err, &syn), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			WriteProblem(w, r, http.StatusBadRequest, CodeValidationFailed, "Ungültiges JSON", "")
		case errors.As(err, &typ):
			WriteValidation(w, r, []FieldError{{Field: typ.Field, Message: "falscher Typ, erwartet " + typ.Type.String()}})
		default:
			WriteValidation(w, r, []FieldError{{Field: "", Message: err.Error()}})
		}
		return false
	}
	if dec.More() {
		WriteProblem(w, r, http.StatusBadRequest, CodeValidationFailed, "Ungültiges JSON", "Mehrere JSON-Werte im Body")
		return false
	}
	return true
}
