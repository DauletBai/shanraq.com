package realtime

import (
	"bufio"
	"crypto/sha1" // Required by the RFC 6455 opening handshake.
	"encoding/base64"
	"encoding/binary"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	textFrame  = 1
	closeFrame = 8
	pingFrame  = 9
	pongFrame  = 10
)

func containsToken(values []string, want string) bool {
	for _, v := range values {
		for token := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), want) {
				return true
			}
		}
	}
	return false
}

func handshake(w http.ResponseWriter, r *http.Request) bool {
	h := r.Header
	if r.ProtoMajor != 1 || r.ProtoMinor != 1 || !containsToken(h.Values("Connection"), "Upgrade") || !containsToken(h.Values("Upgrade"), "websocket") {
		http.Error(w, "WebSocket upgrade required", 400)
		return false
	}
	if len(h.Values("Sec-WebSocket-Version")) != 1 || h.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		w.Header().Set("Upgrade", "websocket")
		http.Error(w, "unsupported WebSocket version", 426)
		return false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(h.Get("Sec-WebSocket-Key"))
	if err != nil || len(key) != 16 || len(h.Values("Sec-WebSocket-Key")) != 1 {
		http.Error(w, "invalid WebSocket key", 400)
		return false
	}
	return true
}

type frame struct {
	op   byte
	data []byte
}

func closing(code uint16) frame { return frame{closeFrame, binary.BigEndian.AppendUint16(nil, code)} }

func writeFrame(w *bufio.Writer, f frame) error {
	var header [10]byte
	header[0] = 128 | f.op
	n := len(f.data)
	size := 2
	switch {
	case n < 126:
		header[1] = byte(n)
	case n <= 65535:
		header[1] = 126
		binary.BigEndian.PutUint16(header[2:], uint16(n))
		size = 4
	default:
		header[1] = 127
		binary.BigEndian.PutUint64(header[2:], uint64(n))
		size = 10
	}
	if _, err := w.Write(header[:size]); err != nil {
		return err
	}
	if _, err := w.Write(f.data); err != nil {
		return err
	}
	return w.Flush()
}

func validClose(code uint16) bool {
	return code >= 3000 && code <= 4999 || code >= 1000 && code <= 1014 && code != 1004 && code != 1005 && code != 1006
}

// decoder keeps partial text across interleaved control frames. The limit
// covers the entire message, including all continuation frames.
type decoder struct {
	reader            io.Reader
	limit             int
	partial           []byte
	fragmented        bool
	frames, maxFrames int
	window            time.Time
}

func (d *decoder) next() (frame, error) {
	for {
		var header [8]byte
		if _, err := io.ReadFull(d.reader, header[:2]); err != nil {
			return frame{}, err
		}
		if d.maxFrames > 0 {
			now := time.Now()
			if !now.Before(d.window) {
				d.window = now.Add(time.Second)
				d.frames = 0
			}
			d.frames++
			if d.frames > d.maxFrames {
				return closing(1008), nil
			}
		}
		fin, op := header[0]&128 != 0, header[0]&15
		length := uint64(header[1] & 127)
		if header[0]&0x70 != 0 || header[1]&128 == 0 || op >= 8 && (!fin || length > 125) {
			return closing(1002), nil
		}
		switch op {
		case 0, 1, 2:
			if (op == 0) != d.fragmented {
				return closing(1002), nil
			}
			if op == 2 {
				return closing(1003), nil
			}
		case closeFrame, pingFrame, pongFrame:
		default:
			return closing(1002), nil
		}
		switch length {
		case 126:
			if _, err := io.ReadFull(d.reader, header[:2]); err != nil {
				return frame{}, err
			}
			length = uint64(binary.BigEndian.Uint16(header[:]))
			if length < 126 {
				return closing(1002), nil
			}
		case 127:
			if _, err := io.ReadFull(d.reader, header[:]); err != nil {
				return frame{}, err
			}
			length = binary.BigEndian.Uint64(header[:])
			if length <= 65535 || length>>63 != 0 {
				return closing(1002), nil
			}
		}
		if op < 8 && length > uint64(d.limit-len(d.partial)) {
			return closing(1009), nil
		}
		if _, err := io.ReadFull(d.reader, header[:4]); err != nil {
			return frame{}, err
		}
		data := make([]byte, int(length))
		if _, err := io.ReadFull(d.reader, data); err != nil {
			return frame{}, err
		}
		for i := range data {
			data[i] ^= header[i%4]
		}
		if op >= 8 {
			if op == closeFrame {
				if len(data) == 1 || len(data) >= 2 && !validClose(binary.BigEndian.Uint16(data)) {
					return closing(1002), nil
				}
				if len(data) > 2 && !utf8.Valid(data[2:]) {
					return closing(1007), nil
				}
			}
			return frame{op, data}, nil
		}
		if d.fragmented {
			data = append(d.partial, data...)
		}
		d.fragmented = !fin
		if !fin {
			d.partial = data
			continue
		}
		d.partial = nil
		if !utf8.Valid(data) {
			return closing(1007), nil
		}
		return frame{textFrame, data}, nil
	}
}

func (c *Channel) socket(w http.ResponseWriter, r *http.Request, s *subscriber, replay []event, receive Receive) {
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "upgrade unavailable", 501)
		return
	}
	defer conn.Close()
	opts := c.hub.opts
	digest := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(digest[:])
	if conn.SetWriteDeadline(time.Now().Add(opts.WriteTimeout)) != nil {
		return
	}
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
	if rw.Flush() != nil {
		return
	}
	write := func(f frame) error {
		if err := conn.SetWriteDeadline(time.Now().Add(opts.WriteTimeout)); err != nil {
			return err
		}
		return writeFrame(rw.Writer, f)
	}
	if !c.replay(r, s, replay, func(e event) error { return write(frame{textFrame, e.wire}) }) {
		return
	}
	refresh := func() error { return conn.SetReadDeadline(time.Now().Add(3 * opts.Heartbeat)) }
	if refresh() != nil {
		return
	}
	// Only the handler writes. Closing the connection unblocks a pending read.
	incoming := make(chan frame)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(incoming)
		d := decoder{reader: rw.Reader, limit: opts.MaxBytes, maxFrames: opts.FramesPerSecond}
		for {
			f, err := d.next()
			if err != nil {
				return
			}
			select {
			case incoming <- f:
			case <-stop:
				return
			}
			if f.op == closeFrame {
				return
			}
		}
	}()
	tick := time.NewTicker(opts.Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			_ = write(closing(1001))
			return
		case <-s.done:
			code := uint16(1001)
			if s.slow {
				code = 1013
			}
			_ = write(closing(code))
			return
		case <-tick.C:
			if !c.allow(r) {
				_ = write(closing(1008))
				return
			}
			if write(frame{op: pingFrame}) != nil {
				return
			}
		case e := <-s.queue:
			if write(frame{textFrame, e.wire}) != nil {
				return
			}
		case f, ok := <-incoming:
			if !ok {
				return
			}
			switch f.op {
			case closeFrame:
				_ = write(f)
				return
			case pingFrame:
				if write(frame{pongFrame, f.data}) != nil {
					return
				}
			case pongFrame:
				if refresh() != nil {
					return
				}
			case textFrame:
				if receive == nil || !c.allow(r) || receive(r, f.data) != nil {
					_ = write(closing(1008))
					return
				}
			}
		}
	}
}
