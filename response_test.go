package shanraq_test

import (
	"encoding/json/v2"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"shanraq.com"
)

func TestJSONResponseSizes(t *testing.T) {
	var value any
	h := shanraq.JSON(201, func(*http.Request) (any, error) { return value, nil })
	large := strings.Repeat("x", 128<<10)
	invalid := struct {
		Prefix string
		Bad    chan int
	}{large, make(chan int)}
	// Fail after a large prefix in both encoders, then reuse the handler.
	for _, value = range []any{invalid, large, invalid, "one", large, large, nil, (*int)(nil), "<&>", []string{"ok"}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		expected, err := json.Marshal(value)
		status := 201
		if err != nil {
			status = 500
			expected = []byte(`{"error":"internal_error"}`)
		}
		if w.Code != status || w.Body.String() != string(expected) || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%T: unexpected response %d (%d bytes)", value, w.Code, w.Body.Len())
		}
	}
}

func TestNoContentSkipsMarshal(t *testing.T) {
	h := shanraq.JSON(204, func(*http.Request) (chan int, error) { return make(chan int), nil })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("DELETE", "/", nil))
	if w.Code != 204 || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" {
		t.Fatal(w)
	}
}

func TestResponseIsolation(t *testing.T) {
	page := template.Must(template.New("page").Parse("<p>{{.}}</p>"))
	load := func(r *http.Request) (string, error) { return r.Header.Get("X-Value"), nil }
	api, html := shanraq.JSON(200, load), shanraq.HTML(page, "page", load)
	var wg sync.WaitGroup
	for worker := range 12 {
		wg.Go(func() {
			for i := range 40 {
				value := fmt.Sprintf("%d-%d<&", worker, i)
				if i%13 == 0 {
					value += strings.Repeat("x", 70<<10)
				}
				r := httptest.NewRequest("GET", "/", nil)
				r.Header.Set("X-Value", value)
				w := httptest.NewRecorder()
				h, want := api, `"`+value+`"`
				if i%2 == 1 {
					h, want = html, "<p>"+template.HTMLEscapeString(value)+"</p>"
				}
				h.ServeHTTP(w, r)
				if w.Code != 200 || w.Body.String() != want {
					t.Errorf("worker %d response %d: unexpected content", worker, i)
					return
				}
				header := w.Header()
				header.Add("Content-Type", "additional")
				if header.Get("X-Content-Type-Options") != "nosniff" {
					t.Error("header values overlap")
					return
				}
				header["X-Content-Type-Options"][0] = "changed"
			}
		})
	}
	wg.Wait()
}
