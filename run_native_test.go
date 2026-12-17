package shanraq

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

func nativeRoutes() *Mux {
	m := new(Mux)
	GetJSON(m, "/items/{id}", func(ctx context.Context, id string) (string, error) {
		if ctx.Value(http.ServerContextKey) != nil {
			return "standard-" + id, nil
		}
		return "native-" + id, nil
	})
	return m
}

func TestNativeSelection(t *testing.T) {
	mux := nativeRoutes()
	cfg := config.HTTP{Addr: "0.0.0.0:8080", NativeHTTP: true, ShutdownTimeout: time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Run(ctx, cfg, mux); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("accepted public bind")
	}
	cfg.Addr = "127.0.0.1:0"
	for _, tc := range []struct {
		routes        http.Handler
		opts          runOptions
		enabled, want bool
	}{
		{mux, runOptions{}, true, true},
		{mux, runOptions{}, false, false},
		{mux, runOptions{tls: new(tls.Config)}, true, false},
		{mux, runOptions{readOnly: true}, true, false},
		{new(Mux), runOptions{}, true, false},
		{http.HandlerFunc(mux.ServeHTTP), runOptions{}, true, false},
		{struct{ *Mux }{mux}, runOptions{}, true, false},
	} {
		cfg.NativeHTTP = tc.enabled
		srv, err := tc.opts.server(cfg, tc.routes)
		_, bounded := srv.(*readhttp.Server)
		if err != nil || (bounded && !tc.opts.readOnly) != tc.want {
			t.Errorf("routes %T: opts %+v, err %v", tc.routes, tc.opts, err)
		}
	}
}

func startNative(t *testing.T, mux *Mux, monitor *observe.Monitor, limit int) (*readhttp.Server, string) {
	t.Helper()
	srv, addr := startUnifiedServer(t, mux, monitor, true, limit)
	return srv.(*readhttp.Server), addr
}

func startUnifiedServer(t *testing.T, mux *Mux, monitor *observe.Monitor, native bool, limit int) (httpEngine, string) {
	t.Helper()
	cfg := config.HTTP{Addr: "127.0.0.1:0", Production: true, AllowedHosts: []string{"example.test"}, NativeHTTP: native && !mux.bounded, StandardHTTP: !native}
	s, err := (runOptions{monitor: monitor}).server(cfg, mux)
	if err != nil {
		t.Fatal(err)
	}
	if native {
		s.(*readhttp.Server).MaxConnections = limit
	}
	ln, err := net.Listen("tcp4", cfg.Addr)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	t.Cleanup(func() {
		s.Close()
		select {
		case err := <-done:
			if !errors.Is(err, http.ErrServerClosed) {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Serve did not stop")
		}
	})
	return s, ln.Addr().String()
}

func sendNative(t *testing.T, addr, wire string) (net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.DialTimeout("tcp4", addr, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, wire); err != nil {
		t.Fatal(err)
	}
	return c, bufio.NewReader(c)
}

func nativeReply(t *testing.T, br *bufio.Reader, method string, status int, want string) string {
	t.Helper()
	resp, err := http.ReadResponse(br, &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != status || (status < 400 && string(body) != want) {
		t.Fatalf("%s: %s %q, want %d %q: %v", method, resp.Status, body, status, want, err)
	}
	id := resp.Header.Get("X-Request-Id")
	if status >= 200 && (id == "" || resp.Header.Get("X-Frame-Options") != "DENY") {
		t.Fatalf("missing policy or request ID: %v", resp.Header)
	}
	return id
}

const nativeHost = " HTTP/1.1\r\nHost: example.test\r\n"
const nativeGet = "GET /items/42" + nativeHost + "\r\n"

func TestNativePipeline(t *testing.T) {
	mux := nativeRoutes()
	var posts atomic.Int32
	mux.HandleFunc("POST /items", func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.Context().Value(http.ServerContextKey) == nil {
			t.Error("expected standard server")
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.WriteHeader(201)
		w.Write(data)
	})
	monitor := observe.New(observe.Options{})
	_, addr := startNative(t, mux, monitor, 0)
	const headers = nativeHost + "User-Agent: Go-http-client/1.1\r\nAccept-Encoding: gzip\r\n\r\n"
	_, br := sendNative(t, addr, "GET /items/1"+headers+"HEAD /items/2"+headers+"GET /items/3"+headers+
		"POST /items"+nativeHost+"Content-Length: 5\r\n\r\nhello"+nativeGet)
	ids := map[string]bool{}
	for _, tc := range []struct {
		method string
		status int
		body   string
	}{
		{"GET", 200, "\"native-1\""}, {"HEAD", 200, ""}, {"GET", 200, "\"native-3\""},
		{"POST", 201, "hello"}, {"GET", 200, "\"standard-42\""},
	} {
		id := nativeReply(t, br, tc.method, tc.status, tc.body)
		if ids[id] {
			t.Fatal("reused request ID")
		}
		ids[id] = true
	}
	if snap := monitor.Snapshot(); posts.Load() != 1 || snap.Requests != 5 || snap.InFlight != 0 {
		t.Fatal(posts.Load(), snap)
	}
}

func TestNativeDispatch(t *testing.T) {
	mux := nativeRoutes()
	override := func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(http.ServerContextKey) == nil {
			t.Error("ordinary handler ran on read server")
		}
		w.WriteHeader(204)
	}
	mux.HandleFunc("GET /items/latest", override)
	mux.ServeMux.HandleFunc("HEAD /items/special", override)
	mux.HandleFunc("POST /items", func(w http.ResponseWriter, r *http.Request) { t.Error("cross-site write reached handler") })
	_, addr := startNative(t, mux, nil, 0)
	for _, tc := range []struct {
		wire   string
		status int
		body   string
	}{
		{nativeGet, 200, "\"native-42\""},
		{"GET /items/latest" + nativeHost + "\r\n", 204, ""},
		{"HEAD /items/special" + nativeHost + "\r\n", 204, ""},
		{"GET /items/%34%32" + nativeHost + "\r\n", 200, "\"standard-42\""},
		{"GET /items/42" + nativeHost + "Cookie: session=test\r\n\r\n", 200, "\"standard-42\""},
		{"GET /items/42" + nativeHost + "Authorization: Bearer test\r\n\r\n", 200, "\"standard-42\""},
		{"GET /items/42" + nativeHost + "Content-Length: 1\r\n\r\nx", 200, "\"standard-42\""},
		{"GET /items/42 HTTP/1.1\r\nHost: invalid.test\r\n\r\n", 421, ""},
		{"POST /items" + nativeHost + "Sec-Fetch-Site: cross-site\r\nContent-Length: 1\r\n\r\nx", 403, ""},
	} {
		method, _, _ := strings.Cut(tc.wire, " ")
		c, br := sendNative(t, addr, tc.wire)
		nativeReply(t, br, method, tc.status, tc.body)
		c.Close()
	}

	// A changed header on the second request must not reuse the first.
	_, br := sendNative(t, addr, nativeGet+"GET /items/7"+nativeHost+"Cookie: a=b\r\n\r\n")
	nativeReply(t, br, "GET", 200, "\"native-42\"")
	nativeReply(t, br, "GET", 200, "\"standard-7\"")
}

func TestNativeContinueAndLimit(t *testing.T) {
	mux := nativeRoutes()
	mux.HandleFunc("POST /items", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.Write(data)
	})
	_, addr := startNative(t, mux, nil, 1)
	c, br := sendNative(t, addr, nativeGet+"POST /items"+nativeHost+"Expect: 100-continue\r\nTransfer-Encoding: chunked\r\n\r\n")
	nativeReply(t, br, "GET", 200, "\"native-42\"")
	nativeReply(t, br, "POST", 100, "")
	// The transferred socket still occupies the only available slot.
	other, err := net.DialTimeout("tcp4", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetDeadline(time.Now().Add(2 * time.Second))
	var p [1]byte
	if n, err := other.Read(p[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("extra socket: %d, %v", n, err)
	}
	if _, err := io.WriteString(c, "5\r\nhello\r\n0\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	nativeReply(t, br, "POST", 200, "hello")
}

func TestNativeShutdown(t *testing.T) {
	for _, force := range []bool{true, false} {
		t.Run(map[bool]string{true: "cancel", false: "drain"}[force], func(t *testing.T) {
			started := make(chan struct{}, 2)
			finished := make(chan error, 2)
			release := make(chan struct{})
			wait := func(ctx context.Context) {
				started <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
				finished <- ctx.Err()
			}
			mux := new(Mux)
			GetJSON(mux, "/items/{id}", func(ctx context.Context, id string) (string, error) { wait(ctx); return id, nil })
			mux.HandleFunc("GET /other", func(w http.ResponseWriter, r *http.Request) { wait(r.Context()); w.WriteHeader(204) })
			s, addr := startNative(t, mux, nil, 0)
			_, a := sendNative(t, addr, nativeGet)
			_, b := sendNative(t, addr, "GET /other"+nativeHost+"\r\n")
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			for range 2 {
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			expired, stop := context.WithCancel(ctx)
			stop()
			if err := s.Shutdown(expired); !errors.Is(err, context.Canceled) {
				t.Fatal("expected pending requests", err)
			}
			if force {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				close(release)
				if err := s.Shutdown(ctx); err != nil {
					t.Fatal(err)
				}
				nativeReply(t, a, "GET", 200, "\"42\"")
				nativeReply(t, b, "GET", 204, "")
			}
			for range 2 {
				select {
				case err := <-finished:
					if force != errors.Is(err, context.Canceled) {
						t.Fatal("unexpected cancellation", err)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
		})
	}
}

func TestUnifiedConcurrentIsolation(t *testing.T) {
	t.Run("standard", func(t *testing.T) { checkConcurrentIsolation(t, false) })
	t.Run("native", func(t *testing.T) { checkConcurrentIsolation(t, true) })
}

// Hold the first request of each connection inside the application. Then
// cross several metadata groups, including a failure and a HEAD. Keep the
// contexts alive until the sockets are closed to detect reuse across calls.
func checkConcurrentIsolation(t *testing.T, native bool) {
	const clients, requests = 128, 80
	type saved struct {
		ctx context.Context
		id  string
	}
	contexts := make(chan saved, clients*requests)
	ready := make(chan struct{}, clients)
	resume := make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	mux := new(Mux)
	GetBoundedJSON(mux, "/items/{id}", func(ctx context.Context, key string) (string, error) {
		id := observe.RequestID(ctx)
		if (ctx.Value(http.ServerContextKey) == nil) != native {
			t.Error("unexpected transport")
		}
		contexts <- saved{ctx, id}
		if key == "first" {
			ready <- struct{}{}
			select {
			case <-resume:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		if key == "invalid" {
			return "", &Problem{Status: 422, Code: "validation_failed"}
		}
		return id, nil
	})
	m := observe.New(observe.Options{})
	s, addr := startUnifiedServer(t, mux, m, native, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var conns [clients]net.Conn
	var readers [clients]*bufio.Reader
	for i := range clients {
		conns[i], readers[i] = sendNative(t, addr, "GET /items/first"+nativeHost+"\r\n")
	}
	for range clients {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("blocked concurrent dispatch")
		}
	}
	if v := m.Snapshot(); v.InFlight != clients || v.Requests != 0 {
		t.Fatalf("unexpected active counters: %+v", v)
	}
	release()
	seen := make(map[string]bool)
	var totalBytes uint64
	for j := range requests {
		method, key, status := "GET", "next", 200
		switch j {
		case 9:
			key, status = "invalid", 422
		case 18:
			method = "HEAD"
		}
		if j != 0 {
			for _, c := range conns {
				if _, err := io.WriteString(c, method+" /items/"+key+nativeHost+"\r\n"); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, br := range readers {
			resp, err := http.ReadResponse(br, &http.Request{Method: method})
			if err != nil {
				t.Fatal(err)
			}
			id := resp.Header.Get("X-Request-ID")
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != status || len(id) != 26 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || seen[id] || resp.Header.Get("X-Frame-Options") != "DENY" {
				t.Fatalf("response %d: %v %s %v", j, err, resp.Status, resp.Header)
			}
			if method == "GET" && status == 200 && string(body) != "\""+id+"\"" || method == "HEAD" && len(body) != 0 {
				t.Fatalf("wrong response for %s: %s", id, body)
			}
			seen[id] = true
			// HEAD runs the callback and records the representation size.
			totalBytes += uint64(resp.ContentLength)
		}
	}
	for _, c := range conns {
		c.Close()
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if len(contexts) != clients*requests {
		t.Fatalf("got %d callbacks", len(contexts))
	}
	for range clients * requests {
		v := <-contexts
		if !seen[v.id] || observe.RequestID(v.ctx) != v.id || v.ctx.Err() != context.Canceled {
			t.Fatal("lost request identity or cancellation")
		}
		delete(seen, v.id)
	}
	if v := m.Snapshot(); v.InFlight != 0 || v.Requests != clients*requests || v.Status[4] != clients || v.Status[2] != clients*(requests-1) || v.Bytes != totalBytes {
		t.Fatalf("incorrect totals: %+v", v)
	}
}

func TestBoundedSelection(t *testing.T) {
	mux := new(Mux)
	GetBoundedJSON(mux, "/status", func(context.Context, string) (string, error) { return "ok", nil })
	for _, tc := range []struct {
		address           string
		host, force, want bool
	}{
		{"127.0.0.1:0", true, false, true},
		{"[::1]:8080", true, false, true},
		{"0.0.0.0:80", true, false, false},
		{"localhost:8080", true, false, false},
		{"127.0.0.1:0", false, false, false},
		{"127.0.0.1:0", true, true, false},
	} {
		cfg := config.HTTP{Addr: tc.address, StandardHTTP: tc.force}
		if tc.host {
			cfg.AllowedHosts = []string{"example.test"}
		}
		for _, r := range []http.Handler{mux, http.HandlerFunc(mux.ServeHTTP), struct{ *Mux }{mux}} {
			engine, err := (runOptions{}).server(cfg, r)
			if err != nil {
				t.Fatal(err)
			}
			_, mixed := engine.(*readhttp.Server)
			if mixed != (tc.want && r == mux) {
				t.Fatalf("unexpected transport %T for %T %+v", engine, r, tc)
			}
			engine.Close()
		}
	}
	cfg := config.HTTP{Addr: "127.0.0.1:0", StandardHTTP: true, NativeHTTP: true}
	if _, err := (runOptions{}).server(cfg, mux); err == nil {
		t.Fatal("conflicting settings accepted")
	}
}

func TestBoundedTransfer(t *testing.T) {
	mux := nativeRoutes() // /items/{id} is an ordinary, unbounded lookup.
	var calls atomic.Int32
	GetBoundedJSON(mux, "/preview/{id}", func(ctx context.Context, id string) (string, error) {
		calls.Add(1)
		if observe.RequestID(ctx) == "" {
			t.Error("missing request ID")
		}
		if ctx.Value(http.ServerContextKey) != nil {
			return "standard-" + id, nil
		}
		return "local-" + id, nil
	})
	m := observe.New(observe.Options{})
	_, addr := startUnifiedServer(t, mux, m, true, 0)
	const local = "GET /preview/one" + nativeHost + "\r\n"
	_, r := sendNative(t, addr, local+nativeGet+local)
	for _, body := range []string{`"local-one"`, `"standard-42"`, `"standard-one"`} {
		nativeReply(t, r, "GET", 200, body)
	}
	for _, header := range []string{"Authorization: Bearer sample", "Cookie: session=test"} {
		_, r = sendNative(t, addr, local+"GET /preview/two"+nativeHost+header+"\r\n\r\n"+local)
		for _, body := range []string{`"local-one"`, `"standard-two"`, `"standard-one"`} {
			nativeReply(t, r, "GET", 200, body)
		}
	}
	_, r = sendNative(t, addr, "GET /preview/three HTTP/1.1\r\nHost: other.test\r\n\r\n")
	nativeReply(t, r, "GET", 421, "")
	if calls.Load() != 8 {
		t.Fatal("duplicate dispatch or invalid host reached callback")
	}
}
