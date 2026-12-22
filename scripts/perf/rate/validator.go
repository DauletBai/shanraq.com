package rate

import (
	"bufio"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

const (
	startLine = "HTTP/1.1 200 OK\r\nDate: "
	idSize    = 26
)

var errFrame = errors.New("unexpected monitored readhttp response")

// Frame is specific to the monitored readhttp fixtures. It deliberately
// rejects other header orders. Never use it to rank different servers.
type Frame struct {
	middle, end string
}

// NewFrame builds the invariant parts once per workload, independently
// of the bytes sent by the server.
func NewFrame(headers http.Header, body string) (Frame, error) {
	var b strings.Builder
	b.WriteString("\r\n")
	if err := headers.Write(&b); err != nil {
		return Frame{}, err
	}
	b.WriteString("Content-Type: application/json\r\nX-Request-Id: ")
	return Frame{b.String(), "\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body}, nil
}

// Validator belongs to one persistent socket. No references to the
// reader buffer survive Discard.
type Validator struct {
	last [idSize]byte
	date [len(http.TimeFormat)]byte
}

func (v *Validator) Read(r *bufio.Reader, frame Frame) error {
	const dateEnd = len(startLine) + len(http.TimeFormat)
	id := dateEnd + len(frame.middle)
	n := id + idSize + len(frame.end)
	p, err := r.Peek(n)
	if err != nil {
		return err
	}
	if string(p[:len(startLine)]) != startLine || string(p[dateEnd:id]) != frame.middle ||
		string(p[id+idSize:]) != frame.end {
		return errFrame
	}
	date := [len(http.TimeFormat)]byte(p[len(startLine):dateEnd])
	if date != v.date || date[0] == 0 {
		if _, err := http.ParseTime(string(date[:])); err != nil {
			return errFrame
		}
		v.date = date
	}
	next := [idSize]byte(p[id : id+idSize])
	if next == v.last {
		return errFrame
	}
	for _, c := range next {
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return errFrame
		}
	}
	v.last = next
	_, err = r.Discard(n)
	return err
}
