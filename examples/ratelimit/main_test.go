package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDemo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		list := clients()
		h := routes(list)
		page := httptest.NewRecorder()
		h.ServeHTTP(page, httptest.NewRequest("GET", "/", nil))
		if page.Code != 200 || !strings.Contains(page.Body.String(), list[1].Token) {
			t.Fatal("missing demo client")
		}
		send := func(mode string, i, want int) {
			t.Helper()
			r := httptest.NewRequest("GET", "/api/"+mode, nil)
			r.Header.Set("Authorization", "Bearer "+list[i].Token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("mode %s client %d got %d, want %d", mode, i, w.Code, want)
			}
		}
		for _, mode := range []string{"user", "key", "ip"} {
			for range 5 {
				send(mode, 0, 204)
			}
			send(mode, 0, 429)
		}
		send("user", 1, 429)
		send("user", 2, 204)
		send("key", 1, 204)
		send("ip", 2, 429)
		time.Sleep(2 * time.Second)
		send("user", 1, 204)
		send("user", 0, 429)
	})
}
