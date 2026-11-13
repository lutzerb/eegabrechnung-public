package serviceapi

import (
	"bytes"
	"net/http"
)

// maxRecordedBody begrenzt, wie viel Antwort für Idempotenz-Wiedergabe gepuffert wird.
const maxRecordedBody = 1 << 20

// recorder fängt Status und (begrenzt) Body einer Antwort mit ab, während sie normal ausgeliefert wird.
type recorder struct {
	http.ResponseWriter
	status   int
	body     bytes.Buffer
	overflow bool
}

func newRecorder(w http.ResponseWriter) *recorder {
	return &recorder{ResponseWriter: w, status: http.StatusOK}
}

func (rc *recorder) WriteHeader(code int) {
	rc.status = code
	rc.ResponseWriter.WriteHeader(code)
}

func (rc *recorder) Write(b []byte) (int, error) {
	if !rc.overflow {
		if rc.body.Len()+len(b) > maxRecordedBody {
			rc.overflow = true
		} else {
			rc.body.Write(b)
		}
	}
	return rc.ResponseWriter.Write(b)
}

// Unwrap erlaubt http.ResponseController den Zugriff auf den echten Writer (Flush, Deadlines).
func (rc *recorder) Unwrap() http.ResponseWriter { return rc.ResponseWriter }
