package ws

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

// echoWire repeats one masked client frame. Include parsing, authorization,
// handler, deadlines and reply framing. No kernel I/O or handshake.
type echoWire struct {
	net.Conn
	wire      []byte
	remaining int
	replies   int
}

func (c *echoWire) Read(dst []byte) (int, error) {
	if c.remaining == 0 {
		return 0, io.EOF
	}
	c.remaining--
	return copy(dst, c.wire), nil
}
func (c *echoWire) Write(src []byte) (int, error) {
	c.replies++
	return len(src), nil
}
func (*echoWire) SetReadDeadline(time.Time) error  { return nil }
func (*echoWire) SetWriteDeadline(time.Time) error { return nil }

func echoPeer() (*peer, *echoWire) {
	const n = 128
	c := &echoWire{wire: append([]byte{129, 254}, binary.BigEndian.AppendUint16(nil, uint16(n))...)}
	c.wire = append(c.wire, 1, 2, 3, 4)
	c.wire = append(c.wire, bytes.Repeat([]byte{'x'}, n)...)
	// All four possible unmasked bytes are valid ASCII.
	ctx, cancel := context.WithCancel(context.Background())
	req := new(Request).WithContext(ctx)
	s := &Server{cfg: Config{
		MaxMessageBytes: 65536, FramesPerSecond: 1 << 30,
		WriteTimeout: 5 * time.Second, PingInterval: 20 * time.Second,
		Authorize: func(*Request) string { return "demo" },
		Handle:    func(ctx context.Context, r *Request, data []byte) ([]byte, error) { return data, nil },
	}}
	p := &peer{cancel: cancel, server: s, req: req, channel: "demo", writer: bufio.NewWriterSize(c, 1024), done: make(chan struct{})}
	return p, c
}

func BenchmarkPeerEcho(b *testing.B) {
	p, c := echoPeer()
	defer p.cancel()
	c.remaining = b.N
	b.ReportAllocs()
	b.ResetTimer()
	p.read(c)
	if c.replies != b.N {
		b.Fatal(c.replies)
	}
}

func inlineEcho(_ *Request, data []byte) ([]byte, error) { return data, nil }

func BenchmarkPeerInline(b *testing.B) {
	p, c := echoPeer()
	defer p.cancel()
	p.server.cfg.Handle = nil
	p.server.cfg.HandleInline = inlineEcho
	c.remaining = b.N
	b.ReportAllocs()
	b.ResetTimer()
	p.read(c)
	if c.replies != b.N {
		b.Fatal(c.replies)
	}
}
