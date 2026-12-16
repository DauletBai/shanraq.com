package main

import (
	"encoding/json/v2"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
)

// BenchmarkResponse isolates response encoding from routing and database work.
// Check exact bytes with a real recorder before discarding output for timing.
func BenchmarkResponse(b *testing.B) {
	type product struct {
		ID    int    `json:"id"`
		Name  string `json:"name"`
		Price int    `json:"price_tiyn"`
	}
	rows := make([]product, 20)
	for i := range rows {
		rows[i] = product{i + 1, "Mint tea", 80000}
	}
	want, err := json.Marshal(rows)
	if err != nil {
		b.Fatal(err)
	}
	page := template.Must(template.New("page").Parse("<main>{{.}}</main>"))
	text := strings.Repeat("Shanraq ", 2048)
	large := strings.Repeat(text, 8)
	for _, tc := range []struct {
		name string
		h    http.Handler
		want string
	}{
		{"JSONList", shanraq.JSON(200, func(*http.Request) ([]product, error) { return rows, nil }), string(want)},
		{"JSONPointer", shanraq.JSON(200, func(*http.Request) (*product, error) { return &rows[0], nil }), `{"id":1,"name":"Mint tea","price_tiyn":80000}`},
		{"JSON16K", shanraq.JSON(200, func(*http.Request) (string, error) { return text, nil }), `"` + text + `"`},
		{"JSON64K", shanraq.JSON(200, func(*http.Request) (string, error) { return large[:65534], nil }), `"` + large[:65534] + `"`},
		{"JSON128K", shanraq.JSON(200, func(*http.Request) (string, error) { return large, nil }), `"` + large + `"`},
		{"HTML16K", shanraq.HTML(page, "page", func(*http.Request) (string, error) { return text, nil }), "<main>" + text + "</main>"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			r := httptest.NewRequest("GET", "/", nil)
			check := httptest.NewRecorder()
			tc.h.ServeHTTP(check, r)
			if check.Code != 200 || check.Body.String() != tc.want {
				b.Fatal("unexpected response")
			}
			w := &sink{make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				clear(w.header)
				tc.h.ServeHTTP(w, r)
			}
		})
	}
}
