package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"shanraq.com"
	"shanraq.com/observe"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPrivateTraffic(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := openTraffic(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := observe.New(observe.Options{})
	l := &waitlist{path: "configured", entries: []signup{{Email: "secret@example.com", Use: "personal", Platform: "macOS", Joined: time.Now(), ReceiptHash: "secret"}, {Use: "secret", Platform: "secret", Joined: time.Now()}, {Joined: time.Now().Add(-2 * lifetime)}}}
	h := m.Measure(a.wrap(routes(t.Context(), new(shanraq.Mux))))
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, browser("GET", "/docs?q=secret"))
			h.ServeHTTP(httptest.NewRecorder(), browser("POST", "/_view"))
			if w.Code != 200 {
				t.Error(w.Code)
			}
		})
	}
	for path, suffix := range destinations {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, browser("GET", path+"?next=secret"))
		if w.Code != 302 || w.Header().Get("Location") != "https://studio.shanraq.com/"+suffix {
			t.Fatal(w)
		}
	}
	for _, path := range []string{"/docs?go-get=1", "/secret", "/traffic.json"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if path == "/traffic.json" && w.Code != 404 {
			t.Fatal("exposed stats")
		}
	}
	if err := a.flush(m, l); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := a.flush(m, l); err != nil {
		t.Fatal(err)
	}
	a, err = openTraffic(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.hours[(time.Now().Unix()/3600-169)%168] = hour{Start: time.Now().Unix()/3600 - 169, Pages: map[string]int{"secret": 5}}
	if err := a.flush(m, l); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(a.file)
	var s trafficReport
	if err != nil || strings.Contains(string(b), "secret") || json.Unmarshal(b, &s) != nil || s.Waitlist != 2 || s.Platforms["macOS"] != 1 || s.Uses["personal"] != 1 {
		t.Fatal("invalid private report", err)
	}
	var pages, demos, total int
	for _, h := range s.Hours {
		pages += h.Pages["/docs"]
		for _, n := range h.Demos {
			demos += n
		}
		for _, n := range h.Latency {
			total += n
		}
	}
	if pages != 20 || demos != 3 || total != 20 {
		t.Fatal(pages, demos, total)
	}
}

func browser(method, path string) *http.Request {
	r := httptest.NewRequest(method, "https://shanraq.com"+path, nil)
	r.Header.Set("Origin", "https://shanraq.com")
	r.Header.Set("User-Agent", "Mozilla/5.0 Safari/605.1.15")
	r.Header.Set("X-Shanraq-Page", "/docs")
	return r
}

func TestAudience(t *testing.T) {
	a := new(traffic)
	h := a.wrap(routes(t.Context(), new(shanraq.Mux)))
	call := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	first := call(browser("POST", "/_view")).Result().Cookies()[0]
	if !first.HttpOnly || !first.Secure || first.MaxAge != 7*86400 {
		t.Fatal("bucket cookie")
	}
	view := browser("POST", "/_view")
	view.AddCookie(first)
	call(view)
	for header, value := range map[string]string{"User-Agent": "Mozilla/5.0 Googlebot", "DNT": "1", "Sec-GPC": "1", "Sec-Purpose": "prefetch", "Origin": "https://other.invalid", "X-Shanraq-Page": "/unknown"} {
		r := browser("POST", "/_view")
		r.Header.Set(header, value)
		call(r)
	}
	w := call(browser("POST", "/privacy?exclude"))
	if w.Code != 303 {
		t.Fatal(w)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.Name != excludeCookie || c.MaxAge != 365*86400 || w.Result().Cookies()[1].MaxAge != -1 {
		t.Fatal("exclusion")
	}
	for _, r := range []*http.Request{browser("POST", "/_view"), browser("GET", "/go/ai"), browser("GET", "/docs"), browser("GET", "/privacy")} {
		r.AddCookie(c)
		w := call(r)
		if r.URL.Path == "/privacy" && !strings.Contains(w.Body.String(), "This browser is excluded.") {
			t.Fatal("missing preference")
		}
	}
	if call(browser("POST", "/privacy?include")).Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("cannot undo")
	}
	h1 := a.current()
	if h1.Pages["/docs"] != 2 || len(h1.Demos) != 0 || h1.Latency != [9]int{} || audience(a.hours[:], h1.Start, 24) != 1 {
		t.Fatal("unfiltered activity")
	}
	h2 := hour{Start: h1.Start - 24, Browsers: make([]byte, bitmapSize)}
	copy(h2.Browsers, h1.Browsers)
	h2.Browsers[0] |= 7
	if audience([]hour{*h1, h2}, h1.Start, 24) != 1 || audience([]hour{*h1, h2}, h1.Start, 168) != audience([]hour{h2}, h1.Start, 168) {
		t.Fatal("window deduplication")
	}
}

func TestConfirmedDelivery(t *testing.T) {
	a := new(traffic)
	transfer := func(count int64, paid, exclude bool) string {
		w := httptest.NewRecorder()
		r := browser("POST", "/_kit")
		if exclude {
			r.AddCookie(&http.Cookie{Name: excludeCookie, Value: "1"})
		}
		a.transfer(w, r, strings.NewReader("12345"), count, paid)
		return w.Header().Get("X-Shanraq-Receipt")
	}
	ack := func(key string) {
		r := browser("POST", "/_received")
		r.Header.Set("X-Shanraq-Receipt", key)
		a.confirm(httptest.NewRecorder(), r)
	}
	key := transfer(5, false, false)
	if key == "" || transfer(5, false, true) != "" {
		t.Fatal("exclusion")
	}
	ack("invented")
	ack(transfer(6, false, false))
	expired := transfer(5, false, false)
	a.pending[expired].until = time.Now().Add(-time.Second)
	ack(expired)
	if a.current().Free != 0 {
		t.Fatal("premature count")
	}
	ack(key)
	ack(key)
	ack(transfer(5, true, false))
	if a.current().Free != 1 || a.current().Paid != 1 {
		t.Fatal("receipt accounting")
	}
}

func TestKitMirror(t *testing.T) {
	t.Setenv("SITE_STATS_DIR", t.TempDir())
	dir := t.TempDir()
	t.Setenv("SITE_KIT_DIR", dir)
	a := &traffic{kits: dir}
	h := a.wrap(routes(t.Context(), new(shanraq.Mux)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, browser("GET", "/docs"))
	if w.Code != 200 || strings.Count(w.Body.String(), "data-kit=") != 6 || !strings.Contains(w.Body.String(), "/static/audience.js") {
		t.Fatal("missing downloads")
	}
	k := kits[0]
	if err := os.WriteFile(dir+"/"+k.Name, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	if checkKits(dir) == nil {
		t.Fatal("corrupt kit")
	}
	for _, tt := range []struct {
		method, name string
		code         int
	}{
		{"GET", k.Name, 404}, {"POST", "../" + k.Name, 404}, {"POST", "studio.zip", 404}, {"POST", k.Name, 200},
	} {
		r := browser(tt.method, "/_kit")
		r.Header.Set("X-Shanraq-Kit", tt.name)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.code || (tt.code == 200 && (w.Body.String() != "sample" || w.Header().Get("X-Shanraq-Receipt") == "")) {
			t.Fatal(tt, w)
		}
	}
}
