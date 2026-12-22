package tcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"shanraq.com/internal/jethttp"
)

func newTestBackend(host string, timeout time.Duration, routes []Endpoint, middleware ...Middleware) (*Server, error) {
	return NewBackend(Options{Host: host, RequestTimeout: timeout, AllowAnonymous: true, Polling: true}, routes, middleware...)
}

func TestAPIStream(t *testing.T) {
	for _, factory := range []func(string, time.Duration, []Endpoint, ...Middleware) (*Server, error){NewAPI, NewPollingAPI, newTestBackend} {
		t.Run("listener", func(t *testing.T) {
			var stored []byte
			var previous context.Context
			calls := 0
			handle := func(ctx context.Context, in Input) Reply {
				calls++
				if RequestID(ctx) != in.ID || previous != nil && RequestID(previous) == in.ID {
					t.Error("request identity leaked across requests")
				}
				if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil || previous != nil && previous.Err() != context.Canceled || len(in.ID) != 26 {
					t.Error("bad handler lifetime")
				}
				previous = ctx
				if in.Method != "POST" && string(in.Param) != "42" {
					t.Error("wrong parameter")
				}
				switch in.Method {
				case "POST":
					stored = in.Body
					return Reply{Status: 201, Body: stored}
				case "PUT":
					stored = in.Body
				case "PATCH":
					var item map[string]int
					if json.Unmarshal(stored, &item) != nil || json.Unmarshal(in.Body, &item) != nil {
						return Reply{Status: 422, Body: []byte("null")}
					}
					stored, _ = json.Marshal(item)
				case "DELETE":
					stored = nil
					return Reply{Status: 204}
				}
				if stored == nil {
					return Reply{Status: 404, Body: []byte("null")}
				}
				return Reply{Status: 200, Body: stored}
			}
			var routes []Endpoint
			for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
				path := "/items/{id}"
				if m == "POST" {
					path = "/items"
				}
				routes = append(routes, Endpoint{m, path, handle})
			}
			s, err := factory("example.test", time.Second, routes)
			if err != nil {
				t.Fatal(err)
			}
			c, peer := net.Pipe()
			defer peer.Close()
			done := make(chan struct{})
			go func() { defer close(done); s.serveConn(context.Background(), c, &connection{}) }()
			peer.SetDeadline(time.Now().Add(4 * time.Second))
			const head = " HTTP/1.1\r\nHost: example.test\r\n"
			const get = "GET /items/42" + head + "\r\n"
			mutation := func(line, body string) string {
				return line + head + "Content-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
			}
			post := mutation("POST /items", `{"v":1}`)
			input := get +
				mutation("PUT /items/42", `{"n":4,"v":2}`) +
				mutation("PATCH /items/42", `{"v":3}`) +
				"HEAD /items/42" + head + "\r\n" +
				mutation("POST /items/42", "{}") +
				mutation("PATCH /items/42", "{]") +
				get + "DELETE /items/42" + head + "\r\n" + get +
				"GET /items" + head + "\r\n" + "POST /items" + head + "\r\n" + get
			go func() {
				for _, part := range []string{post[:len(post)-2], post[len(post)-2:] + input} {
					if _, err := io.WriteString(peer, part); err != nil {
						return
					}
				}
			}()
			br := bufio.NewReader(peer)
			ids := map[string]bool{}
			for _, tc := range []struct {
				m           string
				status      int
				body, allow string
			}{
				{"POST", 201, `{"v":1}`, ""},
				{"GET", 200, `{"v":1}`, ""},
				{"PUT", 200, `{"n":4,"v":2}`, ""},
				{"PATCH", 200, `{"n":4,"v":3}`, ""},
				{"HEAD", 200, "", ""},
				{"POST", 405, `{"error":"method_not_allowed"}`, "GET, HEAD, PUT, PATCH, DELETE"},
				{"PATCH", 400, `{"error":"invalid_json"}`, ""},
				{"GET", 200, `{"n":4,"v":3}`, ""},
				{"DELETE", 204, "", ""},
				{"GET", 404, "null", ""},
				{"GET", 405, `{"error":"method_not_allowed"}`, "POST"},
				{"POST", 400, "", ""},
			} {
				r, err := http.ReadResponse(br, &http.Request{Method: tc.m})
				if err != nil {
					t.Fatal(tc, err)
				}
				body, err := io.ReadAll(r.Body)
				r.Body.Close()
				if err != nil || r.StatusCode != tc.status || string(body) != tc.body || r.Header.Get("Allow") != tc.allow || r.Close != (tc.status == 400 && tc.body == "") {
					t.Fatal(tc, r.Status, string(body), r.Header, err)
				}
				if tc.status == 204 && r.Header.Get("Content-Length") != "" || tc.m == "HEAD" && r.ContentLength != 13 {
					t.Fatal(r.Header)
				}
				id := r.Header.Get("X-Request-Id")
				if !r.Close && (len(id) != 26 || ids[id]) {
					t.Fatal(id)
				}
				ids[id] = true
			}
			if _, err := br.ReadByte(); err != io.EOF {
				t.Fatal(err)
			}
			<-done
			if calls != 8 || previous.Err() != context.Canceled {
				t.Fatal(calls)
			}
		})
	}

}

func TestAPILimitsAndCancellation(t *testing.T) {
	for _, factory := range []func(string, time.Duration, []Endpoint, ...Middleware) (*Server, error){NewAPI, NewPollingAPI, newTestBackend} {
		t.Run("listener", func(t *testing.T) {
			h := func(ctx context.Context, in Input) Reply {
				switch string(in.Param) {
				case "panic":
					panic("test")
				case "timeout":
					<-ctx.Done()
				case "invalid":
					return Reply{Status: 204, Body: []byte("null")}
				default:
					t.Fatal("unexpected handler")
				}
				return Reply{Status: 200, Body: []byte("true")}
			}
			ep := Endpoint{"PUT", "/v/{id}", h}
			for _, routes := range [][]Endpoint{nil, {ep, ep}, {{"HEAD", "/", h}}, {{"GET", "/", nil}}, {{"PUT", "/a//b", h}}, {{"UPDATE", "/", h}}} {
				if _, err := factory("example.test", time.Second, routes); err == nil {
					t.Fatal(routes)
				}
			}
			s, err := factory("example.test", 10*time.Millisecond, []Endpoint{ep})
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				key, host, body string
				status          int
			}{
				{"panic", "example.test", "{}", 500}, {"timeout", "example.test", "{}", 503}, {"invalid", "example.test", "{}", 500},
				{"other", "bad.test", "{}", 421}, {"other", "example.test", "{}{}", 400}, {"other", "example.test", "\"\xff\"", 400},
			} {
				r, _ := s.api.run(context.Background(), jethttp.Request{Path: []byte("/v/" + tc.key), Host: []byte(tc.host)}, "PUT", []byte(tc.body), &jethttp.Fields{}, s.options, &requestIDs{})
				if r.Status != tc.status {
					t.Fatal(tc, r)
				}
			}
			for _, err := range []error{nil, io.EOF} {
				if _, _, e := readBody(strings.NewReader("x"), []byte("a"), 3, err); e == nil {
					t.Fatal("short body")
				}
			}
		})
	}

}

func TestAPIShutdown(t *testing.T) {
	for _, factory := range []func(string, time.Duration, []Endpoint, ...Middleware) (*Server, error){NewAPI, NewPollingAPI, newTestBackend} {
		t.Run("listener", func(t *testing.T) {
			type active struct {
				ctx context.Context
				id  string
			}
			entered := make(chan active, 2)
			finished := make(chan error, 2)
			s, err := factory("example.test", time.Minute, []Endpoint{{
				Method: "GET", Path: "/items/{id}", Handle: func(ctx context.Context, in Input) Reply {
					entered <- active{ctx, in.ID}
					<-ctx.Done()
					finished <- ctx.Err()
					return Reply{Status: 204}
				},
			}})
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			stopped := make(chan error, 1)
			go func() { stopped <- s.Serve(ln) }()
			defer s.Close()
			for range 2 {
				c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				if _, err := io.WriteString(c, "GET /items/42 HTTP/1.1\r\nHost: example.test\r\n\r\n"); err != nil {
					t.Fatal(err)
				}
			}
			timer := time.NewTimer(4 * time.Second)
			defer timer.Stop()
			var first active
			for range 2 {
				select {
				case call := <-entered:
					if call.ctx.Err() != nil || call.id == first.id || call.ctx == first.ctx {
						t.Fatal("shared or inactive context")
					}
					first = call
				case <-timer.C:
					t.Fatal("handler never started")
				}
			}
			s.Close()
			for range 2 {
				select {
				case err := <-finished:
					if err != context.Canceled {
						t.Fatal(err)
					}
				case <-timer.C:
					t.Fatal("handler not canceled")
				}
			}
			if err := <-stopped; !errors.Is(err, net.ErrClosed) {
				t.Fatal(err)
			}
		})
	}

}

func TestAPIFrameBoundaries(t *testing.T) {
	const tail = "GET /next HTTP/1.1\r\nHost: example.test\r\n\r\n"
	full := strings.Repeat(" ", jethttp.MaxBody-2) + "{}"
	for _, n := range []int{0, 1, jethttp.MaxHeader, len(full) - 1, len(full), len(full) + len(tail)} {
		buf := []byte((full + tail)[:n])
		reader := strings.NewReader((full + tail)[n:])
		body, used, err := readBody(reader, buf, len(full), nil)
		if err != nil || string(body) != full || cap(body) != len(body) {
			t.Fatal(n, err)
		}
		rest, err := io.ReadAll(reader)
		if err != nil || string(buf[used:])+string(rest) != tail {
			t.Fatal("lost next request", n)
		}
		clear(buf)
		if string(body) != full {
			t.Fatal("body was borrowed")
		}
	}
}
