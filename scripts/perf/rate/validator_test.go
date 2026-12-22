package rate

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

const (
	sampleID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	sample   = startLine + "Mon, 21 Dec 2026 12:34:56 GMT\r\nX-Test: policy\r\nContent-Type: application/json\r\nX-Request-Id: " + sampleID + "\r\nContent-Length: 2\r\n\r\n{}"
)

func sampleFrame(t testing.TB) Frame {
	t.Helper()
	frame, err := NewFrame(http.Header{"X-Test": {"policy"}}, "{}")
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestReadFrame(t *testing.T) {
	frame := sampleFrame(t)
	next := strings.NewReplacer("56 GMT", "57 GMT", sampleID, "234567GHIJKLMNOPQRSTUVWXYZ").Replace(sample)
	for _, split := range []bool{false, true} {
		var input io.Reader = strings.NewReader(sample + next + next)
		if split {
			input = iotest.OneByteReader(input)
		}
		r := bufio.NewReader(input)
		var v Validator
		for range 2 {
			if err := v.Read(r, frame); err != nil {
				t.Fatal(err)
			}
		}
		if v.Read(r, frame) == nil {
			t.Fatal("accepted repeated ID")
		}
	}
}

func TestInvalidFrame(t *testing.T) {
	frame := sampleFrame(t)
	for _, change := range [][2]string{
		{"200 OK", "500 OK"}, {"HTTP/1.1", "HTTP/1.0"}, {"Mon,", "Bad!"}, {"policy", "broken"},
		{"application/json", "application/xml "}, {sampleID, "1" + sampleID[1:]},
		{"Length: 2", "Length: 3"}, {"{}", "[]"}, {"{}", "{"}, {"X-Test: policy", "X-Test: policy\r\nX-Test: policy"},
		{"\r\n\r\n", "\r\n\n\n"}, {"X-Test: policy", "Connection: close"},
	} {
		wire := strings.Replace(sample, change[0], change[1], 1)
		var v Validator
		if wire == sample || v.Read(bufio.NewReader(strings.NewReader(wire)), frame) == nil {
			t.Errorf("accepted %q", change)
		}
	}
}

func BenchmarkResponseValidator(b *testing.B) {
	frame := sampleFrame(b)
	replies := [2]string{sample, strings.Replace(sample, sampleID, "2"+sampleID[1:], 1)}
	for _, name := range []string{"standard", "frame"} {
		b.Run(name, func(b *testing.B) {
			var src strings.Reader
			r := bufio.NewReader(&src)
			var v Validator
			last := ""
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				src.Reset(replies[i%2])
				r.Reset(&src)
				if name == "frame" {
					if err := v.Read(r, frame); err != nil {
						b.Fatal(err)
					}
					continue
				}
				res, err := http.ReadResponse(r, nil)
				if err != nil {
					b.Fatal(err)
				}
				data, err := io.ReadAll(res.Body)
				res.Body.Close()
				h := res.Header
				id := h.Get("X-Request-Id")
				if err != nil || res.StatusCode != 200 || res.Proto != "HTTP/1.1" || res.Close ||
					res.ContentLength != 2 || string(data) != "{}" || len(h) != 5 ||
					h.Get("Content-Type") != "application/json" || h.Get("X-Test") != "policy" ||
					len(h.Get("Date")) != len(http.TimeFormat) || len(id) != idSize ||
					strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || id == last {
					b.Fatal("invalid response")
				}
				last = id
			}
		})
	}
}
