package readhttp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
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
