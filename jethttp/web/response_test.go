package web

import (
	"strings"
	"testing"
)

func TestPreconditionFailedResponse(t *testing.T) {
	var wire strings.Builder
	w := NewResponse("test")
	w.out = &wire
	Error(w, "Stale version", 412)
	if err := w.send(); err != nil || !strings.HasPrefix(wire.String(), "HTTP/1.1 412 Precondition Failed\r\n") {
		t.Fatal(err, wire.String())
	}
}
