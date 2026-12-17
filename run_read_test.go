package shanraq

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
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

func TestTypedLookupTransports(t *testing.T) {
	for _, read := range []bool{false, true} {
		t.Run(map[bool]string{false: "default", true: "read"}[read], func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			var mux Mux
			GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (string, error) {
				if id == "missing" {
					return "", &Problem{Status: 404, Code: "missing"}
				}
				return id + "/" + observe.RequestID(ctx), nil
			})
			mux.HandleFunc("GET /items/latest", func(w http.ResponseWriter, r *http.Request) {
				h := w.Header()
				h["X-Item"] = []string{"first", "second"}
				w.WriteHeader(http.StatusNoContent)
				h["X-Item"][0] = "changed"
				h.Set("X-Late", "changed")
			})
			cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.test"}}
			srv, err := (runOptions{readOnly: read}).server(cfg, &mux)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- srv.Serve(ln) }()
			defer func() {
				srv.Close()
				if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
					t.Error(err)
				}
			}()
			client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
			defer client.CloseIdleConnections()
			for _, tc := range []struct {
				method, id string
				status     int
				body       string
			}{
				{"GET", "42", 200, ""},
				{"GET", "latest", 204, ""},
				{"GET", "missing", 404, `{"error":"missing"}`},
				{"HEAD", "73", 200, ""},
				{"GET", "73", 200, ""},
			} {
				req, err := http.NewRequestWithContext(t.Context(), tc.method, "http://"+ln.Addr().String()+"/items/"+tc.id, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Host = "example.test"
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(res.Body)
				res.Body.Close()
				id := res.Header.Get("X-Request-Id")
				var values []string
				if tc.id == "latest" {
					values = []string{"first", "second"}
				}
				if !slices.Equal(res.Header.Values("X-Item"), values) || res.Header.Get("X-Late") != "" {
					t.Fatalf("%s %s: unexpected committed headers %v", tc.method, tc.id, res.Header)
				}
				want := tc.body
				if tc.status == 200 && tc.method == "GET" {
					want = `"` + tc.id + "/" + id + `"`
				}
				if err != nil || id == "" || res.Header.Get("X-Frame-Options") != "DENY" || res.StatusCode != tc.status || string(body) != want {
					t.Fatalf("%s %s: status %d, body %q, headers %v, err %v", tc.method, tc.id, res.StatusCode, body, res.Header, err)
				}
			}
		})
	}
}
