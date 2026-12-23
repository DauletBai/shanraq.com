package ws

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"
)

func TestInlineOwnership(t *testing.T) {
	cfg := config()
	cfg.HandleInline = inlineEcho
	cfg.Handle = func(context.Context, *Request, []byte) ([]byte, error) { return nil, nil }
	if _, err := New(cfg); err == nil {
		t.Fatal("accepted ambiguous handler ownership")
	}
	cfg.Handle = nil
	_, dial := start(t, cfg)
	c, r := dial(request, "101")
	// Send multiple frames in one write. A borrowed reply must be flushed
	// before the input buffer advances. A ping may interrupt a split rune.
	frames := [][]byte{
		masked(129, "first"), masked(129, ""), masked(129, "екінші"),
		masked(1, "\xe2"), masked(137, "ping"), masked(128, "\x82\xac"),
		masked(129, "last"), masked(136, "\x03\xe8"),
	}
	if _, err := c.Write(bytes.Join(frames, nil)); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 1, "first")
	expect(t, r, 1, "")
	expect(t, r, 1, "екінші")
	expect(t, r, 10, "ping")
	expect(t, r, 1, "€")
	expect(t, r, 1, "last")
	expect(t, r, 8, "\x03\xe8")
}

func TestInlineRechecksGrantBeforeReply(t *testing.T) {
	var revoked atomic.Bool
	cfg := config()
	cfg.Authorize = func(*Request) string {
		if revoked.Load() {
			return ""
		}
		return "demo"
	}
	cfg.HandleInline = func(_ *Request, data []byte) ([]byte, error) {
		revoked.Store(true)
		return data, nil
	}
	_, dial := start(t, cfg)
	c, r := dial(request, "101")
	if _, err := c.Write(masked(129, "private")); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 8, "\x03\xf0")
}

func TestPayloadBoundaries(t *testing.T) {
	for _, n := range []int{0, 1, 2, 3, 4, 7, 8, 9, 15, 16, 31, 125, 126, 127, 128, 1023, 1024, 1025, 65535, 65536} {
		var wire bytes.Buffer
		wire.WriteByte(129)
		switch {
		case n < 126:
			wire.WriteByte(128 | byte(n))
		case n <= 65535:
			wire.WriteByte(254)
			wire.Write(binary.BigEndian.AppendUint16(nil, uint16(n)))
		default:
			wire.WriteByte(255)
			wire.Write(binary.BigEndian.AppendUint64(nil, uint64(n)))
		}
		key := [4]byte{0x80, 0x32, 0x00, 0xff}
		wire.Write(key[:])
		msg := make([]byte, n)
		for i := range msg {
			msg[i] = byte('a' + i%26)
			wire.WriteByte(msg[i] ^ key[i%4])
		}
		wire.Write(masked(129, "next"))
		for _, borrow := range []bool{false, true} {
			d := decoder{reader: bufio.NewReaderSize(bytes.NewReader(wire.Bytes()), 1024), limit: 65536, borrow: borrow}
			first, err := d.next()
			if err != nil || first.op != 1 || !bytes.Equal(first.data, msg) || cap(first.data) != n {
				t.Fatalf("bad frame length=%d borrow=%t: %v", n, borrow, err)
			}
			if (d.pending != 0) != (borrow && n > 0 && n <= 1024) {
				t.Fatalf("wrong borrow for %d", n)
			}
			second, err := d.next()
			if err != nil || string(second.data) != "next" {
				t.Fatalf("lost next frame after %d: %v", n, err)
			}
			if !borrow && !bytes.Equal(first.data, msg) {
				t.Fatal("owned payload changed")
			}
		}
	}
}

func TestInlineTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the actual handler deadline")
	}
	cfg := config()
	cfg.HandleInline = func(r *Request, b []byte) ([]byte, error) {
		if string(b) == "fast" {
			return b, nil
		}
		<-r.Context().Done()
		return b, nil
	}
	_, dial := start(t, cfg)
	c, r := dial(request, "101")
	if err := c.SetReadDeadline(time.Now().Add(handlerTimeout + 3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(masked(129, "fast")); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 1, "fast")
	if _, err := c.Write(masked(129, "slow")); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 8, "\x03\xf3")
}

// Cover steady-state framing, application dispatch and reply. Establish the
// connection, context, buffers and timer before measuring.
func TestInlineAllocationBudget(t *testing.T) {
	p, c := echoPeer()
	defer p.cancel()
	p.server.cfg.Handle = nil
	p.server.cfg.HandleInline = inlineEcho
	d := decoder{reader: bufio.NewReaderSize(c, 1024), limit: 65536, maxFrames: 1000000, borrow: true}
	var guard watchdog
	defer guard.stop()
	c.remaining = 1002
	alloc := testing.AllocsPerRun(1000, func() {
		f, err := d.next()
		if err != nil || f.op != textFrame || !p.authorized() {
			t.Fatal(err)
		}
		data, ok := p.handle(f.data, &guard)
		if !ok || !p.authorized() || !p.send(c, frame{textFrame, data}) {
			t.Fatal("echo failed")
		}
	})
	if alloc != 0 {
		t.Fatalf("inline echo allocated %.2f objects", alloc)
	}
}
