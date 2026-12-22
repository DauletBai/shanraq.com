package main

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadExactBody(t *testing.T) {
	scratch := make([]byte, 4)
	for _, r := range []io.Reader{
		iotest.OneByteReader(strings.NewReader("abc")),
		iotest.DataErrReader(strings.NewReader("abc")),
	} {
		if got, err := readExactBody(r, scratch); err != nil || string(got) != "abc" {
			t.Fatalf("body %q: %v", got, err)
		}
	}
	for _, r := range []io.Reader{
		strings.NewReader("ab"), strings.NewReader("abcd"),
		io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(io.ErrUnexpectedEOF)),
	} {
		if _, err := readExactBody(r, scratch); err == nil {
			t.Fatal("accepted wrong length or incomplete framing")
		}
	}
}

func TestReadExactChunked(t *testing.T) {
	const prefix = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n"
	for _, end := range []string{"", "0\r\n\r\n"} {
		resp, err := http.ReadResponse(bufio.NewReader(strings.NewReader(prefix+end)), nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := readExactBody(resp.Body, make([]byte, 4))
		resp.Body.Close()
		if (end == "" && err == nil) || (end != "" && (err != nil || string(got) != "abc")) {
			t.Fatalf("end %q: got %q, %v", end, got, err)
		}
	}
}
