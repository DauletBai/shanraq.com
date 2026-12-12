package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMenu(t *testing.T) {
	h := routes()
	for _, tc := range []struct {
		path, want string
		status     int
	}{
		{"/", "Tea menu", 200},
		{"/", "1 200 ₸", 200},
		{"/api/menu", `"price_tiyn":65000`, 200},
		{"/api/menu", `"currency":"KZT"`, 200},
		{"/missing", "", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || w.Header().Get("Content-Language") != "en" {
			t.Errorf("%+v got %d %s", tc, w.Code, w.Body)
		}
	}
}
