package shanraq

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

func TestRunReadOnlyValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.test"}, ShutdownTimeout: time.Second}
	for _, addr := range []string{":0", "localhost:0", "0.0.0.0:0", "[::]:0", "192.0.2.1:0", "[::1%en0]:0"} {
		cfg.Addr = addr
		if err := RunReadOnly(ctx, cfg, http.NotFoundHandler()); err == nil || errors.Is(err, context.Canceled) {
			t.Errorf("accepted %q", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		cfg.Addr = addr
		if err := RunReadOnly(ctx, cfg, http.NotFoundHandler()); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", addr, err)
		}
	}
	cfg.AllowedHosts = nil
	if err := RunReadOnly(ctx, cfg, http.NotFoundHandler()); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("allowed empty production host list")
	}
}

func TestReadEngineLifetime(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "drain", true: "force"}[force], func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.test"}}
			finished := make(chan struct{})
			routes := JSON(200, func(r *http.Request) (string, error) {
				defer close(finished)
				cancel()
				if force {
					<-r.Context().Done()
					panic(http.ErrAbortHandler)
				}
				return observe.RequestID(r.Context()), nil
			})
			server := &readhttp.Server{Handler: Handler(cfg, routes)}
			grace := 2 * time.Second
			if force {
				grace = 20 * time.Millisecond
			}
			done := make(chan error, 1)
			defer server.Close()
			go func() { done <- serve(ctx, ln, server, 0, grace) }()
			client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
			defer client.CloseIdleConnections()
			for _, host := range []string{"bad.test", "example.test"} {
				req, err := http.NewRequest("GET", "http://"+ln.Addr().String(), nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Host = host
				resp, err := client.Do(req)
				if force && host == "example.test" && err != nil {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				id := resp.Header.Get("X-Request-Id")
				if err != nil || id == "" || resp.Header.Get("X-Frame-Options") != "DENY" {
					t.Fatalf("response: %v, %v", resp.Header, err)
				}
				if host == "bad.test" {
					if resp.StatusCode != http.StatusMisdirectedRequest {
						t.Fatal(resp.StatusCode)
					}
				} else if force || resp.StatusCode != 200 || string(body) != `"`+id+`"` {
					t.Fatalf("unexpected response: %v %s", resp.StatusCode, body)
				}
			}
			select {
			case err := <-done:
				if force && !errors.Is(err, context.DeadlineExceeded) || !force && err != nil {
					t.Fatalf("stop: %v", err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("server did not stop")
			}
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("handler did not exit")
			}
		})
	}
}
