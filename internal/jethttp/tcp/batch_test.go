package tcp

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Supply a known TCP segmentation to count Write calls deterministically.
// There is no per-request instrumentation in the measured servers.
type batchConn struct {
	net.Conn
	input  []string
	writes []string
}

func (c *batchConn) Read(p []byte) (int, error) {
	if len(c.input) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.input[0])
	c.input[0] = c.input[0][n:]
	if c.input[0] == "" {
		c.input = c.input[1:]
	}
	return n, nil
}
func (c *batchConn) Write(p []byte) (int, error) {
	c.writes = append(c.writes, string(p))
	return len(p), nil
}
func (*batchConn) Close() error                     { return nil }
func (*batchConn) SetDeadline(time.Time) error      { return nil }
func (*batchConn) SetReadDeadline(time.Time) error  { return nil }
func (*batchConn) SetWriteDeadline(time.Time) error { return nil }

const readOne = "GET /items/1 HTTP/1.1\r\nHost: example.test\r\n\r\n"

func TestReadGroups(t *testing.T) {
	const head = "HEAD /items/2 HTTP/1.1\r\nHost: example.test\r\n\r\n"
	const last = "GET /items/3 HTTP/1.1\r\nHost: example.test\r\nConnection: close\r\n\r\n"
	const bad = "GET /items/4 HTTP/1.1\r\nHost: example.test\r\nHost: example.test\r\n\r\n"
	const put = "PUT /items/5 HTTP/1.1\r\nHost: example.test\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{}"
	for _, tc := range []struct {
		name     string
		disabled bool
		limit    int
		input    []string
		writes   int
		want     string
	}{
		{"off", true, 0, []string{strings.Repeat(readOne, 8)}, 8, "11111111"},
		{"eight", false, 0, []string{strings.Repeat(readOne, 8)}, 1, "11111111"},
		{"bounded", false, 0, []string{strings.Repeat(readOne, 17)}, 3, "11111111111111111"},
		{"limit", false, 2, []string{readOne + head + readOne}, 1, "12"},
		{"close", false, 0, []string{readOne + head + last + readOne}, 1, "123"},
		{"invalid", false, 0, []string{readOne + head + bad + readOne}, 2, "12!"},
		{"fragment", false, 0, []string{readOne + head[:5], head[5:] + last}, 2, "123"},
		{"mutation", false, 0, []string{readOne + head + put + readOne}, 3, "1251"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			h := func(ctx context.Context, in Input) Reply {
				got += string(in.Param)
				if in.Method == "PUT" && string(in.Body) != "{}" {
					t.Error("lost body")
				}
				return JSON(200, string(in.Param))
			}
			s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, BatchReads: !tc.disabled, MaxRequests: tc.limit}, Resource{Get: h, Replace: h}.Routes("/items"))
			if err != nil {
				t.Fatal(err)
			}
			c := &batchConn{input: tc.input}
			s.serveConn(t.Context(), c, &connection{})
			if len(c.writes) != tc.writes || got != strings.TrimSuffix(tc.want, "!") {
				t.Fatalf("writes=%d actions=%q", len(c.writes), got)
			}
			r := bufio.NewReader(strings.NewReader(strings.Join(c.writes, "")))
			seen := map[string]bool{}
			for i, ch := range tc.want {
				method := "GET"
				if ch == '2' {
					method = "HEAD"
				}
				resp, err := http.ReadResponse(r, &http.Request{Method: method})
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				if ch == '!' {
					if resp.StatusCode != 400 || !resp.Close {
						t.Fatal("expected rejection and close")
					}
					continue
				}
				id := resp.Header.Get("X-Request-ID")
				if resp.StatusCode != 200 || len(id) != 26 || seen[id] || resp.Close != (ch == '3' || tc.limit == i+1) {
					t.Fatal(resp)
				}
				seen[id] = true
				if ch == '2' && (len(body) != 0 || resp.ContentLength != 3) || ch != '2' && !bytes.Equal(body, []byte{'"', byte(ch), '"'}) {
					t.Fatalf("response %d: %s", i, body)
				}
			}
			if _, err := r.ReadByte(); err != io.EOF {
				t.Fatal("extra response")
			}
		})
	}
}

func TestReadGroupFlushBoundaries(t *testing.T) {
	for _, reason := range []string{"size", "shutdown", "busy"} {
		t.Run(reason, func(t *testing.T) {
			var s *Server
			calls := 0
			get := func(context.Context, Input) Reply {
				calls++
				if calls == 2 {
					switch reason {
					case "size":
						return JSON(200, strings.Repeat("b", 4096))
					case "shutdown":
						s.draining.Store(true)
					case "busy":
						return JSON(503, "busy")
					}
				}
				return JSON(200, calls)
			}
			var err error
			s, err = NewBackend(Options{Host: "example.test", AllowAnonymous: true, BatchReads: true}, Resource{Get: get}.Routes("/items"))
			if err != nil {
				t.Fatal(err)
			}
			c := &batchConn{input: []string{strings.Repeat(readOne, 3)}}
			s.serveConn(t.Context(), c, &connection{})
			if len(c.writes) == 0 || strings.Count(c.writes[0], "HTTP/1.1 ") != 2 {
				t.Fatal("expected two responses in the first write")
			}
			if reason == "size" {
				if calls != 3 || len(c.writes) != 2 {
					t.Fatal("large group did not flush before the next request")
				}
			} else if calls != 2 || len(c.writes) != 1 || !strings.Contains(c.writes[0], "Connection: close\r\n") {
				t.Fatal("group did not end with connection close")
			}
		})
	}
}

func TestReadGroupRechecksCredentials(t *testing.T) {
	checks, calls := 0, 0
	s, err := NewBackend(Options{Host: "example.test", BatchReads: true, Authenticate: func(_ context.Context, token string) (string, bool) {
		checks++
		return "account", token == "good"
	}}, Resource{Get: func(ctx context.Context, in Input) Reply {
		calls++
		return JSON(200, in.Subject)
	}}.Routes("/items"))
	if err != nil {
		t.Fatal(err)
	}
	wire := func(token string) string {
		return strings.TrimSuffix(readOne, "\r\n") + "Authorization: Bearer " + token + "\r\n\r\n"
	}
	c := &batchConn{input: []string{wire("good") + wire("invalid") + wire("good")}}
	s.serveConn(t.Context(), c, &connection{})
	if checks != 3 || calls != 2 || len(c.writes) != 2 || !strings.Contains(c.writes[0], "401 Unauthorized\r\n") || !strings.Contains(c.writes[0], "WWW-Authenticate: Bearer\r\n") {
		t.Fatalf("checks=%d actions=%d writes=%q", checks, calls, c.writes)
	}
}
