package main

import (
	"encoding/json"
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
			h.ServeHTTP(w, httptest.NewRequest("GET", "/docs?q=secret", nil))
			if w.Code != 200 {
				t.Error(w.Code)
			}
		})
	}
	for path, suffix := range destinations {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path+"?next=secret", nil))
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
