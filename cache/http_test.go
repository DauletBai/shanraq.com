package cache

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func request(h http.Handler, method, url string, headers ...string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, url, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	h.ServeHTTP(w, r)
	return w
}

func TestHTTPVariantsAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewMemory(16)
		calls := 0
		h := HTTP(c, HTTPOptions{TTL: time.Minute, Tags: []string{"menu"}})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Cache-Control", "public")
			w.Header().Set("Vary", "Accept-Language")
			fmt.Fprintf(w, "menu %d", calls)
		}))
		check := func(url, language, status string, expected int) *httptest.ResponseRecorder {
			t.Helper()
			w := request(h, "GET", url, "Accept-Language", language)
			if w.Header().Get("X-Cache") != status || w.Header().Get("Content-Type") != "text/plain" || w.Body.String() != fmt.Sprint("menu ", expected) {
				t.Fatalf("%s %s: %v %q", url, language, w.Header(), w.Body)
			}
			return w
		}
		check("/menu", "en", "MISS", 1)
		time.Sleep(2 * time.Second)
		if check("/menu", "en", "HIT", 1).Header().Get("Age") != "2" {
			t.Fatal("wrong age")
		}
		check("/menu", "kk", "MISS", 2)
		check("/menu?page=2", "en", "MISS", 3)
		check("https://other.example/menu", "en", "MISS", 4)
		time.Sleep(58 * time.Second)
		check("/menu", "en", "MISS", 5)
		if err := c.Invalidate(t.Context(), "menu"); err != nil {
			t.Fatal(err)
		}
		check("/menu", "kk", "MISS", 6)
	})
}

func TestHTTPBypassRequests(t *testing.T) {
	calls := 0
	h := HTTP(NewMemory(2), HTTPOptions{TTL: time.Minute})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Cache-Control", "public")
		fmt.Fprint(w, calls)
	}))
	request(h, "GET", "/")
	for _, header := range []string{"Cookie", "Authorization", "Cache-Control", "Pragma", "Range", "If-None-Match", "If-Modified-Since", "Upgrade"} {
		if request(h, "GET", "/", header, "x").Body.String() == "1" {
			t.Fatalf("hit for %s", header)
		}
	}
	for _, method := range []string{"POST", "HEAD", "PUT"} {
		if request(h, method, "/").Body.String() == "1" {
			t.Fatalf("hit for %s", method)
		}
	}
	if request(h, "GET", "/").Body.String() != "1" {
		t.Fatal("shared entry replaced")
	}
}

func TestHTTPBypassResponses(t *testing.T) {
	for _, tc := range []struct{ field, value string }{
		{"Cache-Control", ""}, {"Cache-Control", "private"}, {"Cache-Control", "public, no-store"}, {"Cache-Control", "public, no-cache"},
		{"Set-Cookie", "sid=123"}, {"Vary", "*"}, {"Vary", "Origin"}, {"X-User", "sam"}, {"Expires", "0"},
		{"flush", ""}, {"error", ""}, {"large", ""},
	} {
		t.Run(tc.field+tc.value, func(t *testing.T) {
			calls := 0
			h := HTTP(NewMemory(2), HTTPOptions{TTL: time.Minute, MaxBytes: 2})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Cache-Control", "public")
				switch tc.field {
				case "flush":
					_ = http.NewResponseController(w).Flush()
				case "error":
					w.WriteHeader(http.StatusNotFound)
				case "large":
					fmt.Fprint(w, "large")
				default:
					w.Header().Set(tc.field, tc.value)
				}
				fmt.Fprint(w, calls)
			}))
			request(h, "GET", "/")
			w := request(h, "GET", "/")
			if calls != 2 || tc.field == "large" && w.Body.String() != "large2" || tc.field == "error" && w.Code != 404 {
				t.Fatal(calls, w)
			}
		})
	}
}

func TestHTTPConcurrentRequests(t *testing.T) {
	for _, policy := range []string{"public", "private"} {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			h := HTTP(NewMemory(2), HTTPOptions{TTL: time.Minute})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				time.Sleep(time.Second)
				w.Header().Set("Cache-Control", policy)
				fmt.Fprint(w, r.Header.Get("X-Caller"))
			}))
			var group sync.WaitGroup
			for i := range 10 {
				group.Go(func() {
					id := fmt.Sprint(i)
					w := request(h, "GET", "/", "X-Caller", id)
					if policy == "private" && w.Body.String() != id {
						t.Error("private response shared")
					}
				})
			}
			group.Wait()
			if policy == "public" && calls.Load() != 1 || policy == "private" && calls.Load() != 10 {
				t.Fatal(policy, calls.Load())
			}
		})
	}
}
