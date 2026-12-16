package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTrafficDuringSwitch(t *testing.T) {
	var calls atomic.Int64
	entered := make(chan string, 2)
	release := make(chan struct{})
	start := func(id string) *backend {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			calls.Add(1)
			if req.URL.Path == "/slow" {
				entered <- id
				select {
				case <-release:
				case <-req.Context().Done():
					return
				}
			}
			fmt.Fprint(w, id)
		}))
		t.Cleanup(s.Close)
		return target(id + "@" + s.Listener.Addr().String())
	}
	r := &router{blue: start("v1"), green: start("v2")}
	r.active.Store(&route{live: r.blue})
	front := httptest.NewServer(r)
	t.Cleanup(front.Close)
	client := &http.Client{Timeout: 10 * time.Second}
	request := func(path string) string {
		resp, err := client.Post(front.URL+path, "text/plain", nil)
		if err != nil {
			t.Error(err)
			return ""
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || err != nil || string(body) != "v1" && string(body) != "v2" {
			t.Errorf("unexpected response: %d %q %v", resp.StatusCode, body, err)
		}
		return string(body)
	}
	var slow sync.WaitGroup
	defer func() { close(release); slow.Wait() }()
	for _, pair := range [][2]string{{"v1", "v2"}, {"v2", "v1"}} {
		slow.Go(func() {
			if got := request("/slow"); got != pair[0] {
				t.Errorf("in-flight request moved to %q", got)
			}
		})
		select {
		case id := <-entered:
			if id != pair[0] {
				t.Fatal(id)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("request did not reach its backend")
		}
		if !r.change(pair[0], pair[1]) || r.change(pair[0], pair[1]) || request("/") != pair[1] {
			t.Fatal("switch did not honor expected release")
		}
	}

	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			from, to := "v1", "v2"
			for range 50 {
				if worker == 0 {
					if !r.change(from, to) {
						t.Error("switch failed")
					}
					from, to = to, from
				}
				request("/")
			}
		})
	}
	wg.Wait()
	if got := calls.Load(); got != 404 {
		t.Fatalf("received %d backend requests, want 404", got)
	}
}
