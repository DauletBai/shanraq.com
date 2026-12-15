package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// BenchmarkReadRoutes covers both handlers used by the HTTP comparison.
func BenchmarkReadRoutes(b *testing.B) {
	rows := make([]item, 20)
	for i := range rows {
		rows[i].ID = strconv.Itoa(i + 1)
	}
	h := shanraqRoutes(rows)
	for _, path := range []string{"/items/42", "/items"} {
		b.Run(path, func(b *testing.B) {
			base := httptest.NewRequest("GET", path, nil)
			w := &sink{make(http.Header)}
			r := new(http.Request)
			b.ReportAllocs()
			for b.Loop() {
				*r = *base
				clear(w.header)
				h.ServeHTTP(w, r)
			}
		})
	}
}
