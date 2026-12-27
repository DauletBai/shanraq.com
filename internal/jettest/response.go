// Package jettest checks JetHTTP's fixed-length wire format in local tests.
// It is not a general HTTP client.
package jettest

import (
	"bufio"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"
)

type Response struct {
	Header        textproto.MIMEHeader
	ContentLength int
	Close         bool
}

// Read checks framing and consumes exactly one response on a test socket.
func Read(t testing.TB, r *bufio.Reader, method string, status int) (Response, string) {
	t.Helper()
	tp := textproto.NewReader(r)
	line, err := tp.ReadLine()
	if err != nil || !strings.HasPrefix(line, fmt.Sprintf("HTTP/1.1 %d ", status)) {
		t.Fatalf("expected HTTP/1.1 %d, got %q (%v)", status, line, err)
	}
	h, err := tp.ReadMIMEHeader()
	if err != nil || len(h.Values("Transfer-Encoding")) != 0 {
		t.Fatalf("unexpected framing %v (%v)", h, err)
	}
	if dates := h.Values("Date"); len(dates) != 1 {
		t.Fatalf("expected one Date header, got %v", dates)
	} else if _, err := time.Parse("Mon, 02 Jan 2006 15:04:05 GMT", dates[0]); err != nil {
		t.Fatal(err)
	}
	result := Response{Header: h, Close: strings.EqualFold(h.Get("Connection"), "close")}
	lengths := h.Values("Content-Length")
	if status == 204 {
		if len(lengths) != 0 {
			t.Fatal("unexpected length for 204")
		}
		return result, ""
	}
	if len(lengths) != 1 {
		t.Fatalf("expected one content length, got %v", lengths)
	}
	n, err := strconv.Atoi(lengths[0])
	if err != nil || n < 0 || n > 64<<10 {
		t.Fatal("invalid response length", lengths)
	}
	result.ContentLength = n
	if method == "HEAD" {
		return result, ""
	}
	b := make([]byte, n)
	if _, err = io.ReadFull(r, b); err != nil {
		t.Fatal(err)
	}
	return result, string(b)
}
