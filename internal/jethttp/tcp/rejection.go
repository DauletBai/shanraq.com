package tcp

import (
	"io"
	"time"
)

// Rejection is a terminal response before dispatch. Never copy request
// fields into the status line or headers. The caller closes the socket.
type Rejection uint8

const (
	BadRequest Rejection = iota
	Forbidden
	Misdirected
	UnsupportedWebSocketVersion
)

func (r Rejection) Send(w io.Writer) {
	var status string
	switch r {
	case BadRequest:
		status = "400 Bad Request"
	case Forbidden:
		status = "403 Forbidden"
	case Misdirected:
		status = "421 Misdirected Request"
	case UnsupportedWebSocketVersion:
		status = "400 Bad Request"
	default:
		return
	}
	b := make([]byte, 0, 160)
	b = append(b, "HTTP/1.1 "...)
	b = append(b, status...)
	b = append(b, "\r\nDate: "...)
	b = time.Now().UTC().AppendFormat(b, "Mon, 02 Jan 2006 15:04:05 GMT")
	if r == UnsupportedWebSocketVersion {
		b = append(b, "\r\nSec-WebSocket-Version: 13"...)
	}
	b = append(b, "\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"...)
	_, _ = w.Write(b)
}
