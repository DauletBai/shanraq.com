package shanraq

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/observe"
)

func TestRunTLSConfiguration(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := config.HTTP{Addr: "127.0.0.1:0", ShutdownTimeout: time.Second}
	for _, tc := range []*tls.Config{nil, {}} {
		if err := RunTLS(ctx, cfg, http.NotFoundHandler(), tc); err == nil || errors.Is(err, context.Canceled) {
			t.Fatalf("accepted missing certificate source: %v", err)
		}
	}
	for _, tc := range []*tls.Config{
		{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, nil }},
		{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { return nil, nil }},
	} {
		if err := RunTLS(ctx, cfg, http.NotFoundHandler(), tc); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation before listening: %v", err)
		}
		cfg.Production = true
		if err := RunTLS(ctx, cfg, http.NotFoundHandler(), tc); err == nil || errors.Is(err, context.Canceled) {
			t.Fatalf("accepted production without approved hosts: %v", err)
		}
		cfg.Production = false
	}
}

func TestDirectTLSHandler(t *testing.T) {
	// Reuse the standard library's localhost certificate and trust pool.
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	pair := fixture.TLS.Certificates
	roots := fixture.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	fixture.Close()
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.test"}}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("missing TLS state")
		}
		io.WriteString(w, observe.RequestID(r.Context()))
	})
	srv, err := runOptions{tls: &tls.Config{Certificates: pair}}.server(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, srv, 0, 3*time.Second) }()
	for _, major := range []int{1, 2} {
		protocols := new(http.Protocols)
		protocols.SetHTTP1(major == 1)
		protocols.SetHTTP2(major == 2)
		tr := &http.Transport{Protocols: protocols, TLSClientConfig: &tls.Config{RootCAs: roots}}
		defer tr.CloseIdleConnections()
		for _, host := range []string{"other.test", "example.test"} {
			req, err := http.NewRequestWithContext(ctx, "GET", "https://"+ln.Addr().String()+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = host
			resp, err := tr.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			id := resp.Header.Get("X-Request-Id")
			if err != nil || resp.ProtoMajor != major || id == "" || resp.Header.Get("X-Frame-Options") != "DENY" {
				t.Fatalf("HTTP/%d: %s %v %v", major, resp.Proto, resp.Header, err)
			}
			if host == "example.test" {
				if resp.StatusCode != 200 || string(body) != id {
					t.Fatalf("bad response: %d %q", resp.StatusCode, body)
				}
			} else if resp.StatusCode != http.StatusMisdirectedRequest {
				t.Fatalf("rejected host got %d", resp.StatusCode)
			}
		}
		tr.CloseIdleConnections()
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTypedLookupTLS(t *testing.T) {
	var mux Mux
	GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (string, error) {
		return id + "/" + observe.RequestID(ctx), nil
	})
	for _, h2 := range []bool{false, true} {
		s := httptest.NewUnstartedServer(Handler(config.HTTP{}, &mux))
		s.EnableHTTP2 = h2
		s.StartTLS()
		defer s.Close()
		for _, method := range []string{"GET", "HEAD"} {
			req, err := http.NewRequestWithContext(t.Context(), method, s.URL+"/items/42", nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := s.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			id := res.Header.Get("X-Request-Id")
			want := `"42/` + id + `"`
			if method == "HEAD" {
				want = ""
			}
			if err != nil || res.StatusCode != 200 || (res.ProtoMajor == 2) != h2 || id == "" || string(body) != want {
				t.Fatalf("%s %s: %s %q %v", method, res.Proto, res.Status, body, err)
			}
		}
	}
}
