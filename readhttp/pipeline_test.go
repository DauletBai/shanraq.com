package readhttp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"shanraq.com/internal/respond"
)

type pipelineConn struct {
	replayConn
	src            strings.Reader
	dst            bytes.Buffer
	writes, failAt int
}

func (c *pipelineConn) Read(b []byte) (int, error) { return c.src.Read(b) }
func (c *pipelineConn) Write(b []byte) (int, error) {
	c.writes++
	if c.writes == c.failAt {
		return len(b) - 1, nil
	}
	return c.dst.Write(b)
}

func (c *pipelineConn) run(s *Server, input string) *bufio.Reader {
	c.src.Reset(input)
	ctx, cancel := context.WithCancel(context.Background())
	conn := &connection{Conn: c, cancel: cancel}
	s.active = map[*connection]struct{}{conn: {}}
	s.serveConn(ctx, conn)
	return bufio.NewReader(&c.dst)
}

func pipelineGET(id string) string {
	return "GET /items/" + id + " HTTP/1.1\r\nHost: test\r\n\r\n"
}

func checkReply(t *testing.T, br *bufio.Reader, status int, want string) *http.Response {
	t.Helper()
	r, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil || r.StatusCode != status || string(got) != want {
		t.Fatalf("got %d %.80q (%v), want %d %.80q", r.StatusCode, got, err, status, want)
	}
	return r
}

func TestPipelineBound(t *testing.T) {
	for _, tc := range []struct {
		enabled, wrapped bool
		writes           int
	}{
		{false, false, 17}, {true, false, 3}, {true, true, 17},
	} {
		m := replayPublic()
		m.BatchWrites = tc.enabled
		s := &Server{Handler: m}
		if tc.wrapped {
			s.Handler = http.HandlerFunc(m.ServeHTTP)
		}
		var input strings.Builder
		for i := range 17 {
			input.WriteString(pipelineGET(strconv.Itoa(i)))
		}
		c := new(pipelineConn)
		br := c.run(s, input.String())
		if c.writes != tc.writes {
			t.Fatalf("%+v: got %d writes", tc, c.writes)
		}
		for i := range 17 {
			checkReply(t, br, 200, `{"id":"`+strconv.Itoa(i)+`"}`)
		}
		if _, err := br.ReadByte(); err != io.EOF {
			t.Fatal("extra reply")
		}
	}
}

func TestPipelineBoundaries(t *testing.T) {
	for _, end := range []string{"abort", "drain", "error", "large", "short"} {
		t.Run(end, func(t *testing.T) {
			m := &PublicMux{BatchWrites: true}
			s := &Server{Handler: m}
			var calls []string
			large := strings.Repeat("a", vectorThreshold)
			GetJSON(m, "/items/{id}", func(_ context.Context, id string) (string, error) {
				calls = append(calls, id)
				switch id {
				case "abort":
					panic(http.ErrAbortHandler)
				case "drain":
					s.stop(false)
				case "error":
					return "", errors.New("private")
				case "large":
					return large, nil
				}
				return id, nil
			})
			c := new(pipelineConn)
			if end == "short" {
				c.failAt = 2
			}
			br := c.run(s, pipelineGET("initial")+pipelineGET("queued")+pipelineGET(end)+pipelineGET("last")+pipelineGET("a%2Fb"))
			checkReply(t, br, 200, `"initial"`)
			if end != "short" {
				checkReply(t, br, 200, `"queued"`)
			}
			wantCalls := 3
			switch end {
			case "short":
				wantCalls = 4
				if c.writes != 2 {
					t.Fatal("continued after a short write")
				}
			case "drain":
				if !checkReply(t, br, 200, `"drain"`).Close {
					t.Fatal("missing close during shutdown")
				}
			case "error", "large":
				wantCalls = 5
				if end == "error" {
					checkReply(t, br, 500, `{"error":"internal_error"}`)
				} else {
					checkReply(t, br, 200, `"`+large+`"`)
				}
				checkReply(t, br, 200, `"last"`)
				checkReply(t, br, 200, `"a/b"`)
			}
			if len(calls) != wantCalls {
				t.Fatalf("unexpected calls %v", calls)
			}
			if _, err := br.ReadByte(); err != io.EOF {
				t.Fatal("extra reply")
			}
		})
	}
}

func TestNativeBatchWrites(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		h, mux := monitoredLookup()
		s := NewNative(&http.Server{Handler: h}, mux)
		s.NativeBatchWrites = enabled
		s.native.Close()
		var input strings.Builder
		for i := range 17 {
			input.WriteString(strings.Replace(pipelineGET(strconv.Itoa(i)), "Host: test", "Host: example.test", 1))
		}
		c := new(pipelineConn)
		br := c.run(s, input.String())
		want := 17
		if enabled {
			want = 3
		}
		if c.writes != want {
			t.Fatalf("enabled=%t: got %d writes, want %d", enabled, c.writes, want)
		}
		seen := map[string]bool{}
		for i := range 17 {
			r := checkReply(t, br, 200, `{"id":"`+strconv.Itoa(i)+`"}`)
			id := r.Header.Get("X-Request-ID")
			if id == "" || seen[id] {
				t.Fatalf("invalid request ID at %d", i)
			}
			seen[id] = true
		}
	}
}

func TestNativeBatchHandoff(t *testing.T) {
	for _, last := range []string{
		"GET /ordinary HTTP/1.1\r\nHost: example.test\r\n\r\n",
		"GET /items/3 HTTP/1.1\r\nHost: example.test\r\nCookie: id=test\r\n\r\n",
		"POST /ordinary HTTP/1.1\r\nHost: example.test\r\nContent-Length: 3\r\n\r\nabc",
		"GET /items/3 HTTP/1.1\r\nHost: ex",
	} {
		h, mux := monitoredLookup()
		s := NewNative(&http.Server{Handler: h}, mux)
		s.NativeBatchWrites = true
		s.native.queue = make(chan net.Conn, 1)
		s.open = 1
		c := new(pipelineConn)
		br := c.run(s, "GET /items/1 HTTP/1.1\r\nHost: example.test\r\n\r\nGET /items/2 HTTP/1.1\r\nHost: example.test\r\n\r\n"+last)
		checkReply(t, br, 200, `{"id":"1"}`)
		checkReply(t, br, 200, `{"id":"2"}`)
		if c.writes != 1 || len(s.native.queue) != 1 {
			t.Fatal("missing flush or handoff")
		}
		conn := <-s.native.queue
		data, err := io.ReadAll(conn)
		if err != nil || string(data) != last {
			t.Fatalf("bad handoff: %q, %v", data, err)
		}
		conn.Close()
	}
}

// A more specific unmarked route must leave the batch, even when its
// request line and headers look identical to a preceding bounded lookup.
func TestMixedBatchPrecedence(t *testing.T) {
	mux := http.NewServeMux()
	var calls int
	bounded := respond.NewLookup("/items/{id}", func(_ context.Context, id string) (string, error) {
		calls++
		return id, nil
	}, nil)
	bounded.Bounded = true
	mux.Handle(bounded.Pattern, bounded)
	override := respond.NewLookup("/items/other", func(context.Context, string) (string, error) {
		t.Fatal("unmarked route executed on readhttp")
		return "", nil
	}, nil)
	mux.Handle(override.Pattern, override)
	s := NewMixed(&http.Server{Handler: mux}, mux)
	s.NativeBatchWrites = true
	s.native.queue = make(chan net.Conn, 1)
	s.open = 1
	c := new(pipelineConn)
	last := pipelineGET("other") + pipelineGET("4")
	br := c.run(s, pipelineGET("1")+pipelineGET("2")+last)
	checkReply(t, br, 200, `"1"`)
	checkReply(t, br, 200, `"2"`)
	if calls != 2 || c.writes != 1 || len(s.native.queue) != 1 {
		t.Fatal("unexpected dispatch or handoff")
	}
	conn := <-s.native.queue
	defer conn.Close()
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != last {
		t.Fatalf("handoff: %q (%v)", got, err)
	}
}
