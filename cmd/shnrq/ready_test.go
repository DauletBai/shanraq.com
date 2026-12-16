package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadyArguments(t *testing.T) {
	for _, args := range [][]string{
		{}, {"ftp://example.com"}, {"https://example.com/readyz"}, {"http://example.com:0"},
		{"https://example.com#section"}, {"https://example.com?token=secret"}, {"https://user:secret@example.com"},
		{"-host", "host/path", "https://example.com"}, {"-release", "two words", "https://example.com"},
		{"-timeout", "0", "https://example.com"}, {"-successes", "0", "https://example.com"},
		{"https://example.com", "https://second.example.com"},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := runReady(ctx, args, io.Discard); err == nil || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "secret") {
			t.Errorf("unexpected result for %q: %v", args, err)
		}
	}
}

func TestReadyCommand(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "shop.test" || r.Method != "GET" || r.Header.Get("Cache-Control") != "no-cache" {
			t.Error("incorrect request")
		}
		calls.Add(1)
		w.Header().Set("X-Shanraq-Release", "v1")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		io.WriteString(w, `{"status": "ok"}`)
	}))
	defer server.Close()
	var buf bytes.Buffer
	args := []string{"-json", "-host", "shop.test", "-successes", "1", "-release", "v1", server.URL + "/"}
	if err := runReady(t.Context(), args, &buf); err != nil {
		t.Fatal(err)
	}
	var result readyReport
	if json.Unmarshal(buf.Bytes(), &result) != nil || !result.Ready || result.Health != 200 || result.Readiness != 200 || result.Attempts != 1 || calls.Load() != 2 {
		t.Fatal(buf.String())
	}
	buf.Reset()
	args = []string{"-timeout", "200ms", "-release", "v2", "-json", "-host", "shop.test", server.URL}
	if err := runReady(t.Context(), args, &buf); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if json.Unmarshal(buf.Bytes(), &result) != nil || result.Ready || result.Readiness != 0 || result.Failure != "/healthz release mismatch" {
		t.Fatal(buf.String())
	}
}

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadyStability(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rounds := 0
		client := &http.Client{Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
			status := 200
			h := http.Header{"Content-Type": {"application/json"}, "X-Shanraq-Release": {"v2"}}
			switch r.URL.Path {
			case "/healthz":
				rounds++
			case "/readyz":
				if rounds == 2 {
					status = 503
				}
				if rounds == 4 {
					h.Set("X-Shanraq-Release", "v1")
				}
			default:
				t.Fatal(r.URL.Path)
			}
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
		})}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		result := waitReady(ctx, client, "http://example.test", "", "v2", 2)
		if !result.Ready || result.Consecutive != 2 || result.Attempts != 6 || rounds != 6 {
			t.Fatal(result)
		}
	})
}

func TestReadyRejectsFalsePositives(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/ok", 302)
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `{"status":"ok"}`)
		case "/large":
			io.WriteString(w, `{"status":"ok"}`+strings.Repeat(" ", 1024))
		case "/duplicate":
			io.WriteString(w, `{"status":"failed","status":"ok"}`)
		case "/conflict":
			w.Header().Add("X-Shanraq-Release", "v1")
			w.Header().Add("X-Shanraq-Release", "v2")
			io.WriteString(w, `{"status":"ok"}`)
		case "/ok":
			io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	defer server.Close()
	client := probeClient()
	client.Transport = server.Client().Transport
	for _, path := range []string{"/redirect", "/html", "/large", "/duplicate", "/conflict", "/ok"} {
		release := ""
		if path == "/conflict" {
			release = "v1"
		}
		_, failure := checkProbe(t.Context(), client, server.URL, path, "", release)
		if (failure == "") != (path == "/ok") {
			t.Errorf("%s: %q", path, failure)
		}
	}
	if hits.Load() != 6 {
		t.Error("unexpected redirect")
	}
}

func TestReadyCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &http.Client{Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, r.Context().Err()
	})}
	result := waitReady(ctx, client, "https://example.test", "", "", 1)
	if result.Ready || result.Attempts != 1 || result.Readiness != 0 {
		t.Fatal(result)
	}
}
