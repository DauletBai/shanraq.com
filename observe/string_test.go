package observe

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

type shortStringWriter struct {
	http.ResponseWriter
}

func (shortStringWriter) WriteString(string) (int, error) { return 2, io.ErrShortWrite }

func TestMonitorStringWrites(t *testing.T) {
	base := httptest.NewRecorder()
	w := response{ResponseWriter: shortStringWriter{base}}
	n, err := io.WriteString(w.writer(), "text")
	if err != io.ErrShortWrite || n != 2 || w.status != 200 || w.bytes != 2 || base.Body.Len() != 0 {
		t.Fatal("string fast path or partial write accounting lost")
	}
	// Hide StringWriter to force the ordinary Write fallback.
	w = response{ResponseWriter: struct{ http.ResponseWriter }{base}}
	w.WriteHeader(201)
	n, err = io.WriteString(w.writer(), "text")
	if err != nil || n != 4 || w.status != 201 || w.bytes != 4 || base.Body.String() != "text" {
		t.Fatal("incorrect fallback or explicit status")
	}
}
