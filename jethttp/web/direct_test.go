package web

import (
	"bytes"
	"net/textproto"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"testing"
)

func TestDirectPage(t *testing.T) {
	h := DirectPage(template.Must(template.New("p").Parse("{{.}}")), "p", "<Go>")
	r := &Request{Header: make(textproto.MIMEHeader)}
	captured := NewResponse("test")
	h(captured, r)
	if captured.Body.String() != "&lt;Go&gt;" {
		t.Fatal(captured.Body)
	}
	captured.Body.Bytes()[0] = '!'
	for _, tc := range []struct{ head, cached bool }{{false, false}, {true, false}, {false, true}} {
		var wire bytes.Buffer
		w := NewResponse("test")
		w.out = &wire
		w.head = tc.head
		if tc.cached {
			r.Header.Set("If-None-Match", captured.Header().Get("ETag"))
		}
		h(w, r)
		w.Header().Set("X-After", "yes")
		if wire.Len() != 0 || w.Body.Len() != 0 {
			t.Fatal("sent or copied early")
		}
		if err := w.send(); err != nil {
			t.Fatal(err)
		}
		headers, body, ok := strings.Cut(wire.String(), "\r\n\r\n")
		if !ok || !strings.Contains(headers, "X-After: yes") {
			t.Fatal(headers)
		}
		if tc.cached {
			if w.Code != 304 || body != "" || w.BytesWritten() != 0 || strings.Contains(headers, "Content-Length:") {
				t.Fatal(wire.String())
			}
		} else if w.Code != 200 || w.BytesWritten() != 10 || !strings.Contains(headers, "Content-Length: 10") || tc.head && body != "" || !tc.head && body != "&lt;Go&gt;" {
			t.Fatal(wire.String())
		}
	}
}

func TestDirectPageRejectsMixedOutput(t *testing.T) {
	p := template.Must(template.New("p").Parse("{{.}}"))
	h := DirectPage(p, "p", "hello")
	for _, mix := range []func(*Response){
		func(w *Response) { w.Write([]byte("extra")) },
		func(w *Response) { w.Body.WriteString("extra") },
		func(w *Response) { w.Stream(strings.NewReader("a"), 1) },
		func(w *Response) { Render(w, 200, p, "p", "extra") },
		func(w *Response) { h(w, new(Request)) },
		func(w *Response) { w.Header().Set("X-Late", "bad\r\nvalue") },
	} {
		var wire bytes.Buffer
		w := NewResponse("test")
		w.out = &wire
		h(w, new(Request))
		mix(w)
		if w.send() == nil || wire.Len() != 0 {
			t.Fatal("mixed output")
		}
	}
	var wire bytes.Buffer
	w := NewResponse("test")
	w.out = &wire
	DirectPage(p, "p", strings.Repeat("x", maxBufferedBody+1))(w, new(Request))
	if w.send() == nil || wire.Len() != 0 {
		t.Fatal("oversized page")
	}
}

func TestDirectHTML(t *testing.T) {
	const want = "<p>Tea &amp; coffee</p>"
	data := []byte(want)
	h := DirectHTML(data)
	clear(data)
	r := new(Request)
	first := NewResponse("test")
	h(first, r)
	tag := first.Header().Get("ETag")
	if first.Body.String() != want || tag == "" || first.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatal("incorrect snapshot")
	}
	clear(first.Body.Bytes())
	var wire bytes.Buffer
	w := NewResponse("test")
	w.out = &wire
	h(w, r)
	if w.Body.Len() != 0 || w.BytesWritten() != int64(len(want)) || w.send() != nil || !strings.HasSuffix(wire.String(), "\r\n\r\n"+want) {
		t.Fatal("live page copied or mutated")
	}
	r.Header = textproto.MIMEHeader{}
	r.Header.Set("If-None-Match", tag)
	cached := NewResponse("test")
	h(cached, r)
	if cached.Code != 304 || cached.BytesWritten() != 0 {
		t.Fatal("incorrect cache validation")
	}
	for _, bad := range [][]byte{{0xff}, make([]byte, maxBufferedBody+1)} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("accepted invalid HTML")
				}
			}()
			DirectHTML(bad)
		}()
	}
}
