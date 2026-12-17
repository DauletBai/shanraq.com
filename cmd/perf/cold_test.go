package main

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"shanraq.com"
)

// Separate application construction and the first call on a fresh mux
// from a warm handler. Process start and sockets are measured separately.
func BenchmarkJSONStages(b *testing.B) {
	rows := make([]item, 20)
	for i := range rows {
		rows[i].ID = strconv.Itoa(i + 1)
	}
	want, err := json.Marshal(rows)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Register", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			shanraqRoutes(rows)
		}
	})
	for _, tc := range []struct{ name, path, want string }{
		{"Lookup", lookup.path, lookup.want}, {"List", "/items", string(want)},
	} {
		base := httptest.NewRequest("GET", tc.path, nil)
		mux := shanraqRoutes(rows)
		check := httptest.NewRecorder()
		mux.ServeHTTP(check, base.Clone(b.Context()))
		if check.Code != 200 || check.Body.String() != tc.want || check.Header().Get("X-Content-Type-Options") != "nosniff" {
			b.Fatal("invalid response")
		}
		for _, phase := range []string{"FreshMux", "Warm"} {
			b.Run(tc.name+"/"+phase, func(b *testing.B) {
				w := &sink{make(http.Header)}
				req := new(http.Request)
				b.ReportAllocs()
				for b.Loop() {
					h := mux
					if phase == "FreshMux" {
						h = shanraqRoutes(rows)
					}
					*req = *base
					clear(w.header)
					h.ServeHTTP(w, req)
				}
			})
		}
	}
}

// A service typically registers the same output type on many routes.
func BenchmarkJSONRegistration(b *testing.B) {
	type entry struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Price     int64  `json:"price"`
		Available bool   `json:"available"`
	}
	b.ReportAllocs()
	for b.Loop() {
		shanraq.JSON(200, func(*http.Request) (entry, error) { return entry{}, nil })
	}
}
