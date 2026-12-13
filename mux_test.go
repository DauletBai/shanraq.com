package shanraq_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"shanraq.com"
)

func TestMuxPatterns(t *testing.T) {
	var mux shanraq.Mux
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Item", r.PathValue("id"))
	})
	mux.Handle("DELETE /items/{id}", http.NotFoundHandler())
	patterns := mux.Patterns()
	if !slices.Equal(patterns, []string{"DELETE /items/{id}", "GET /items/{id}"}) {
		t.Fatal(patterns)
	}
	patterns[0] = "changed"
	if mux.Patterns()[0] != "DELETE /items/{id}" {
		t.Fatal("patterns are not a snapshot")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("HEAD", "/items/42", nil))
	if w.Header().Get("Item") != "42" {
		t.Fatal("net/http path and method semantics changed")
	}
}
