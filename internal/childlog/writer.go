// Package childlog observes startup messages from Shanraq application processes.
package childlog

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"net/netip"
)

// Child output can split a diagnostic or JSON event across several writes.
// Forward all bytes and inspect only a bounded prefix of each startup line.
type Writer struct {
	Dst   io.Writer
	Match func([]byte) bool
	line  []byte
}

func (w *Writer) Write(data []byte) (int, error) {
	n, err := w.Dst.Write(data)
	for len(data) > 0 && w.Match != nil {
		part, rest, complete := bytes.Cut(data, []byte{'\n'})
		w.line = append(w.line, part[:min(len(part), 4096-len(w.line))]...)
		if !complete {
			break
		}
		if w.Match(w.line) {
			w.Match = nil
		}
		w.line = w.line[:0]
		data = rest
	}
	return n, err
}

// Listening forwards stdout and reports the first matching loopback listener.
// The caller must provide a buffered channel so output can drain during shutdown.
func Listening(dst io.Writer, production bool, address chan<- string) *Writer {
	return &Writer{Dst: dst, Match: func(line []byte) bool {
		var event struct {
			Message    string `json:"msg"`
			Addr       string `json:"addr"`
			Production bool   `json:"production"`
			TLS        bool   `json:"tls"`
		}
		if json.Unmarshal(line, &event) != nil || event.Message != "listening" || event.Production != production || event.TLS {
			return false
		}
		addr, err := netip.ParseAddrPort(event.Addr)
		if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
			return false
		}
		address <- addr.String()
		return true
	}}
}
