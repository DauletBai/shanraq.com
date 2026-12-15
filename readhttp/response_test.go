package readhttp

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"testing"

	"shanraq.com/internal/webpolicy"
)

func TestPolicyHeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(http.Header)
		fast   bool
	}{
		{"JSON", func(http.Header) {}, true},
		{"HTML", func(h http.Header) { h.Set("Content-Type", "text/html; charset=utf-8") }, true},
		{"extra", func(h http.Header) { h.Add("Set-Cookie", "a=b") }, false},
		{"policy", func(h http.Header) { h.Set("Content-Security-Policy", "default-src 'none'") }, false},
		{"missing", func(h http.Header) { h.Del("X-Frame-Options"); h.Set("X-Test", "ok") }, false},
		{"duplicate", func(h http.Header) { h.Add("Referrer-Policy", "origin") }, false},
		{"newline", func(h http.Header) { h.Set("X-Request-Id", "ID\r\nX-Test: invalid") }, false},
		{"multiple", func(h http.Header) { h.Add("X-Request-Id", "OTHER") }, false},
		{"media", func(h http.Header) { h.Set("Content-Type", "text/plain") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := response{header: make(http.Header)}
			webpolicy.Apply(w.header)
			w.header.Set("Content-Type", "application/json")
			w.header.Set("X-Request-Id", "ABC123")
			tc.change(w.header)
			if w.writePolicyHeaders() != tc.fast {
				t.Fatal("unexpected serialization path")
			}
			w.wire.Reset()
			var standard bytes.Buffer
			standard.WriteString("HTTP/1.1 200 OK\r\n")
			w.header.Write(&standard)
			w.WriteHeader(200)
			parse := func(b *bytes.Buffer) http.Header {
				b.WriteString("\r\n")
				r, err := http.ReadResponse(bufio.NewReader(b), nil)
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				r.Header.Del("Date")
				return r.Header
			}
			if got, want := parse(&w.wire), parse(&standard); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

type interruptedConn struct {
	net.Conn
	writes int
}

func (c *interruptedConn) Write(p []byte) (int, error) {
	c.writes++
	if c.writes == 1 {
		return len(p), nil
	}
	return len(p) / 2, io.ErrUnexpectedEOF
}

func TestInterruptedTransfer(t *testing.T) {
	w := response{header: make(http.Header)}
	if _, err := w.Write(make([]byte, bodyLimit)); err != nil {
		t.Fatal(err)
	}
	c := new(interruptedConn)
	if w.send(c, false) || c.writes != 2 {
		t.Fatal("expected connection close after partial body write")
	}
	if w.body != nil || w.wire.Cap() > retainedLimit {
		t.Fatal("large buffer retained after partial write")
	}
	for _, p := range w.parts[:cap(w.parts)] {
		if p != nil {
			t.Fatal("write descriptor retained response storage")
		}
	}
}

func TestStatusPrefixIsolation(t *testing.T) {
	w := response{header: make(http.Header)}
	const fixed = "Tue, 15 Dec 2026 00:00:00 GMT"
	for _, tc := range []struct {
		status int
		date   string
	}{
		{200, "auto"}, {201, "auto"}, {200, fixed}, {404, fixed},
		{200, ""}, {204, ""}, {404, "auto"}, {200, "auto"},
	} {
		w.reset()
		if tc.date == "" {
			w.header["Date"] = nil
		} else if tc.date != "auto" {
			w.header.Set("Date", tc.date)
		}
		// Simulate a stale cached prefix without waiting for a wall clock tick.
		if tc.status == 404 && tc.date == "auto" {
			w.second = -1
			w.okPrefix = []byte("stale")
		}
		w.WriteHeader(tc.status)
		w.header.Set("Date", "late")
		c := new(bufferConn)
		if !w.send(c, false) {
			t.Fatal("send failed")
		}
		r, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != tc.status || r.Status != strconv.Itoa(tc.status)+" "+http.StatusText(tc.status) {
			t.Fatal(r.Status)
		}
		dates := r.Header.Values("Date")
		switch tc.date {
		case "auto":
			if _, err := http.ParseTime(r.Header.Get("Date")); err != nil || len(dates) != 1 {
				t.Fatalf("invalid date %q", dates)
			}
		case "":
			if len(dates) != 0 {
				t.Fatal(dates)
			}
		default:
			if len(dates) != 1 || dates[0] != fixed {
				t.Fatal(dates)
			}
		}
	}
}
