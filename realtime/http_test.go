package realtime

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json/v2"

	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
)

func server(t *testing.T, h *Hub, c *Channel, receive Receive) *httptest.Server {
	mux := http.NewServeMux()
	mux.Handle("GET /events", c.SSE())
	mux.Handle("GET /socket", c.WebSocket(receive))
	s := httptest.NewServer(shanraq.Handler(config.HTTP{}, mux))
	t.Cleanup(s.Close)
	t.Cleanup(h.Close)
	return s
}

type peer struct {
	body   io.ReadCloser
	stream *bufio.Reader
	socket bool
}

func attach(t *testing.T, server *httptest.Server, path, after string) peer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", server.URL)
	ws := strings.HasPrefix(path, "/socket")
	if ws {
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Version", "13")
		req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	} else if after != "" {
		req.Header.Set("Last-Event-ID", after)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if ws {
		if resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
			t.Fatal(resp.Status, resp.Header)
		}
	} else if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(resp.Status, resp.Header)
	}
	return peer{resp.Body, bufio.NewReader(resp.Body), ws}
}

type envelope struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	Type    string `json:"type"`
	Data    int    `json:"data"`
}

func (p peer) next(t *testing.T) envelope {
	t.Helper()
	var wire []byte
	var id string
	if p.socket {
		f, err := readFrame(p.stream)
		if err != nil || f.op != textFrame {
			t.Fatal("expected text", f.op, err)
		}
		wire = f.data
	} else {
		for {
			line, err := p.stream.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, "id: ") {
				id = strings.TrimSpace(line[4:])
			}
			if strings.HasPrefix(line, "data: ") {
				wire = []byte(line[6:])
				break
			}
		}
	}
	var e envelope
	if err := json.Unmarshal(wire, &e); err != nil || e.ID == "" || e.Channel != "orders" || !p.socket && id != e.ID {
		t.Fatal(e, err)
	}
	return e
}

func TestTransports(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	h := New(ctx, Options{})
	c := h.Channel("orders", Public)
	s := server(t, h, c, func(r *http.Request, b []byte) error {
		var n int
		if err := json.Unmarshal(b, &n); err != nil {
			return err
		}
		return c.Publish(n)
	})
	sse := attach(t, s, "/events", "")
	ws := attach(t, s, "/socket", "")
	first := sse.next(t)
	if first != ws.next(t) || first.Type != "ready" {
		t.Fatal(first)
	}
	sender := ws.body.(io.Writer)
	if _, err := sender.Write(append(masked(137, "abc"), masked(129, "42")...)); err != nil {
		t.Fatal(err)
	}
	if f, err := readFrame(ws.stream); err != nil || f.op != 10 || string(f.data) != "abc" {
		t.Fatal(f, err)
	}
	got := ws.next(t)
	if got != sse.next(t) || got.Data != 42 {
		t.Fatal(got)
	}
	sse.body.Close()
	for _, p := range []peer{attach(t, s, "/events?after=old", first.ID), attach(t, s, "/socket?after="+first.ID, "")} {
		if p.next(t) != first || p.next(t) != got {
			t.Fatal("replay mismatch")
		}
	}
	stop()
	f, err := readFrame(ws.stream)
	if err != nil || f.op != 8 || binary.BigEndian.Uint16(f.data) != 1001 {
		t.Fatal(f, err)
	}
}

func TestAdmission(t *testing.T) {
	h := New(t.Context(), Options{MaxConnections: 1})
	c := h.Channel("orders", func(r *http.Request) bool { return r.Header.Get("Authorization") == "ok" })
	for _, tc := range []struct {
		auth, origin string
		ws           bool
		want         int
	}{
		{"", "", false, 403}, {"", "", true, 403}, {"ok", "https://other.test", true, 403},
		{"ok", "http://example.test", false, 403}, {"ok", "https://example.test", true, 400},
	} {
		r := httptest.NewRequest("GET", "https://example.test/", nil)
		r.Header.Set("Authorization", tc.auth)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		c.handler(tc.ws, nil).ServeHTTP(w, r)
		if w.Code != tc.want || h.Stats().Active != 0 {
			t.Fatal(tc, w.Code, h.Stats())
		}
	}
}

func TestRecheck(t *testing.T) {
	var allowed atomic.Bool
	allowed.Store(true)
	h := New(t.Context(), Options{Heartbeat: 100 * time.Millisecond})
	c := h.Channel("orders", func(*http.Request) bool { return allowed.Load() })
	s := server(t, h, c, nil)
	ws := attach(t, s, "/socket", "")
	ws.next(t)
	sse := attach(t, s, "/events", "")
	sse.next(t)
	allowed.Store(false)
	for {
		f, err := readFrame(ws.stream)
		if err != nil {
			t.Fatal(err)
		}
		if f.op == pingFrame {
			continue
		}
		if f.op != closeFrame || binary.BigEndian.Uint16(f.data) != 1008 {
			t.Fatal(f)
		}
		break
	}
	if _, err := io.ReadAll(sse.stream); err != nil {
		t.Fatal(err)
	}
}

// TestFanout holds both kinds of real connections open simultaneously.
func TestFanout(t *testing.T) {
	n := 32
	if value := os.Getenv("REALTIME_CLIENTS"); value != "" {
		var err error
		n, err = strconv.Atoi(value)
		if err != nil || n < 2 || n > 4096 {
			t.Fatal("REALTIME_CLIENTS must be 2..4096")
		}
	}
	h := New(t.Context(), Options{MaxConnections: n, Heartbeat: time.Minute})
	c := h.Channel("orders", Public)
	s := server(t, h, c, nil)
	clients := make([]peer, n)
	for i := range clients {
		clients[i] = attach(t, s, []string{"/socket", "/events"}[i%2], "")
		if clients[i].next(t).Type != "ready" {
			t.Fatal(i)
		}
	}
	resp, err := s.Client().Get(s.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 429 || h.Stats().Active != n {
		t.Fatal(resp.StatusCode, h.Stats())
	}
	const count = 20
	started := time.Now()
	for i := range count {
		if err := c.Publish(i); err != nil {
			t.Fatal(err)
		}
	}
	for j, p := range clients {
		for i := range count {
			if e := p.next(t); e.Type != "message" || e.Data != i || e.ID != c.id(uint64(i+1)) {
				t.Fatalf("peer %d event %d: %v", j, i, e)
			}
		}
	}
	t.Logf("%d open connections, %d ordered deliveries in %s", n, count*n, time.Since(started))
	if h.Stats().Slow != 0 {
		t.Fatal(h.Stats())
	}
	shutdown, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := h.Shutdown(shutdown); err != nil {
		t.Fatal(err, h.Stats())
	}
	for _, p := range clients {
		p.body.Close()
	}
	if h.Stats().Active != 0 {
		t.Fatal(h.Stats())
	}
}

func TestProxyOrigin(t *testing.T) {
	r := httptest.NewRequest("GET", "http://internal.test/events", nil)
	r.Header.Set("Origin", "https://shop.example")
	r.Header.Set("X-Forwarded-Proto", "https")
	if sameOrigin(r, "") || !sameOrigin(r, "https://shop.example") {
		t.Fatal("wrong proxy origin")
	}
	r.Header.Add("Origin", "https://shop.example")
	if sameOrigin(r, "https://shop.example") {
		t.Fatal("ambiguous origin")
	}
}

func TestRevokeDuringReplay(t *testing.T) {
	var allowed atomic.Bool
	allowed.Store(true)
	h := New(t.Context(), Options{Heartbeat: time.Millisecond})
	ch := h.Channel("orders", func(*http.Request) bool { return allowed.Load() })
	if err := ch.Publish(1); err != nil {
		t.Fatal(err)
	}
	s, events, err := ch.subscribe(ch.id(0))
	if err != nil {
		t.Fatal(err)
	}
	defer ch.release(s)
	r := httptest.NewRequest("GET", "/events", nil)
	writes := 0
	ok := ch.replay(r, s, events, func(event) error {
		writes++
		allowed.Store(false)
		time.Sleep(2 * time.Millisecond)
		return nil
	})
	if ok || writes != 1 {
		t.Fatal("continued after revocation")
	}
}
