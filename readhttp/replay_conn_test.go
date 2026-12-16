package readhttp

import (
	"bytes"
	"io"
	"net"
	"time"
)

// Drive the actual connection loop, including parsing, routing, response
// framing and cancellation, without an HTTP client or socket syscalls.
type replayConn struct {
	net.Conn
	left, replies int
	bad           bool
}

func (c *replayConn) RemoteAddr() net.Addr        { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *replayConn) SetDeadline(time.Time) error { return nil }
func (c *replayConn) Close() error                { return nil }

func (c *replayConn) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	c.left--
	if c.left%2 == 0 {
		return copy(p, "GET /items/42 HTTP/1.1\r\nHost: example.test\r\nUser-Agent: test\r\n\r\n"), nil
	}
	return copy(p, "GET /items/73 HTTP/1.1\r\nHost: example.test\r\nUser-Agent: test\r\n\r\n"), nil
}

func (c *replayConn) Write(p []byte) (int, error) {
	want := "\r\n\r\n" + `{"id":"42"}`
	if c.left%2 != 0 {
		want = "\r\n\r\n" + `{"id":"73"}`
	}
	if !bytes.HasPrefix(p, []byte("HTTP/1.1 200 OK\r\n")) || !bytes.HasSuffix(p, []byte(want)) {
		c.bad = true
	}
	c.replies++
	return len(p), nil
}

func (c *replayConn) LocalAddr() net.Addr              { return c.RemoteAddr() }
func (c *replayConn) SetReadDeadline(time.Time) error  { return nil }
func (c *replayConn) SetWriteDeadline(time.Time) error { return nil }
