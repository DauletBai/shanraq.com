package tcp

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
)

// Readers may return the last bytes and EOF together. Never read beyond
// that point, even when the last frame spans multiple reads.
type finalReadConn struct {
	batchConn
	ended bool
}

func (c *finalReadConn) RemoteAddr() net.Addr { return &net.TCPAddr{} }

func (c *finalReadConn) Read(b []byte) (int, error) {
	if c.ended {
		panic("unexpected read after EOF")
	}
	n, err := c.batchConn.Read(b)
	if len(c.input) == 0 {
		c.ended = true
		return n, io.EOF
	}
	return n, err
}

func TestWebsiteFinalRead(t *testing.T) {
	const post = "POST /save HTTP/1.1\r\nHost: example.test\r\nContent-Length: 3\r\n\r\n"
	for _, tc := range []struct {
		name   string
		chunks []string
		want   string
	}{
		{"one", []string{readOne}, "/items/1"},
		{"split header", []string{readOne[:14], readOne[14:]}, "/items/1"},
		{"pipeline", []string{readOne + post + "abc" + readOne}, "/items/1/save:abc/items/1"},
		{"split body", []string{post + "a", "bc"}, "/save:abc"},
		{"partial body", []string{readOne + post + "ab"}, "/items/1"},
		{"partial header", []string{readOne + "GET /"}, "/items/1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got strings.Builder
			s, err := NewWebsite(WebOptions{Hosts: []string{"example.test"}, MaxBody: 3,
				Dispatch: func(_ io.Writer, req *WebRequest, _ bool) error {
					got.WriteString(req.URL.Path)
					if len(req.Body) != 0 {
						got.WriteByte(':')
						got.Write(req.Body)
					}
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			c := &finalReadConn{batchConn: batchConn{input: tc.chunks}}
			s.serveWeb(t.Context(), c, &connection{})
			if got.String() != tc.want {
				t.Fatalf("dispatches %q, want %q", got.String(), tc.want)
			}
		})
	}
}

func FuzzWebsiteHeader(f *testing.F) {
	for _, wire := range []string{
		readOne,
		"POST /form HTTP/1.1\r\nHost: site.test\r\nContent-Length: 123\r\n\r\n",
		"GET /ws HTTP/1.1\r\nHost: site.test\r\nConnection: keep-alive, Upgrade\r\nUpgrade: websocket\r\n\r\n",
		"HEAD /assets/?q=1 HTTP/1.1\r\nHost: site.test\r\nConnection: close\r\n\r\n",
	} {
		f.Add([]byte(wire))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		const maxBody = 4096
		if len(b) > 16<<10 {
			return
		}
		for _, socket := range []bool{false, true} {
			r, n, closeAfter := parseWebsite(b, maxBody, socket)
			if r == nil {
				continue
			}
			if strings.Index(string(b), "\r\n\r\n") != len(b)-4 || n < 0 || n > maxBody || r.Host == "" || r.Host != r.Header.Get("Host") || r.URL == nil {
				t.Fatal("invalid website frame")
			}
			if r.Header.Get("Transfer-Encoding") != "" || (r.Method == "HEAD" || r.Method == "GET") && n != 0 {
				t.Fatal("unexpected body framing")
			}
			if socket && (r.Method != "GET" || closeAfter || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket")) {
				t.Fatal("invalid upgrade")
			}
			if !socket && closeAfter != strings.EqualFold(r.Header.Get("Connection"), "close") {
				t.Fatal("connection policy mismatch")
			}
		}
	})
}

func TestAPIFinalRead(t *testing.T) {
	const put = "PUT /items/1 HTTP/1.1\r\nHost: example.test\r\nContent-Type: Application/JSON\r\nContent-Length: 2\r\n\r\n"
	for _, chunks := range [][]string{{readOne + put + "{}"}, {readOne + put + "{", "}"}} {
		var calls []string
		h := func(_ context.Context, in Input) Reply {
			calls = append(calls, in.Method+string(in.Body))
			return JSON(200, true)
		}
		s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, BatchReads: true}, Resource{Get: h, Replace: h}.Routes("/items"))
		if err != nil {
			t.Fatal(err)
		}
		c := &finalReadConn{batchConn: batchConn{input: chunks}}
		s.serveConn(t.Context(), c, &connection{})
		if strings.Join(calls, ",") != "GET,PUT{}" || len(c.writes) != 2 || !strings.Contains(c.writes[1], "Connection: close\r\n") {
			t.Fatal(calls, c.writes)
		}
	}
}
