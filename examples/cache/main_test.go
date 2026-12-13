package main

import (
	"encoding/json/v2"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/cache"
)

func TestDemo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := routes(cache.NewMemory(8))
		check := func(status string, query, render int64) {
			t.Helper()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/report", nil))
			var got report
			if json.Unmarshal(w.Body.Bytes(), &got) != nil || w.Header().Get("X-Cache") != status || got != (report{120, query, render}) {
				t.Fatal(w.Header(), w.Body)
			}
		}
		check("MISS", 1, 1)
		check("HIT", 1, 1)
		time.Sleep(10 * time.Second)
		check("MISS", 1, 2)
		for _, status := range []int{403, 204} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/invalidate", nil)
			if status == 204 {
				req.Header.Set("X-Shanraq-Request", "1")
			}
			h.ServeHTTP(w, req)
			if w.Code != status {
				t.Fatal(w.Code)
			}
		}
		check("MISS", 2, 3)
	})
}
