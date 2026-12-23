package ws

import (
	"bufio"
	"encoding/binary"
	"io"
	"time"
	"unicode/utf8"
)

const (
	textFrame  = 1
	closeFrame = 8
	pingFrame  = 9
	pongFrame  = 10
)

type frame struct {
	op   byte
	data []byte
}

func closing(code uint16) frame { return frame{closeFrame, binary.BigEndian.AppendUint16(nil, code)} }

func frameHeader(header []byte, f frame) []byte {
	header = append(header, 128|f.op, 0)
	n := len(f.data)
	switch {
	case n < 126:
		header[1] = byte(n)
	case n <= 65535:
		header[1] = 126
		header = binary.BigEndian.AppendUint16(header, uint16(n))
	default:
		header[1] = 127
		header = binary.BigEndian.AppendUint64(header, uint64(n))
	}
	return header
}

func writeFrame(w *bufio.Writer, f frame) error {
	header := frameHeader(w.AvailableBuffer(), f)
	if _, err := w.Write(header); err != nil {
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
	header            [8]byte
	reader            io.Reader
	borrow            bool
	pending           int
	limit             int
	partial           []byte
	fragmented        bool
	frames, maxFrames int
	window            time.Time
}

// Repeating a four-byte mask in both halves lets each word use a
// single XOR. The remaining bytes always start at mask offset zero.
func unmask(data, key []byte) {
	mask := uint64(binary.LittleEndian.Uint32(key))
	mask |= mask << 32
	for len(data) >= 8 {
		binary.LittleEndian.PutUint64(data, binary.LittleEndian.Uint64(data)^mask)
		data = data[8:]
	}
	for i := range data {
		data[i] ^= key[i&3]
	}
}

// payload borrows only complete text frames. Control frames can outlive
// the reader and fragments must survive intervening reads.
func (d *decoder) payload(n int, borrow bool) ([]byte, error) {
	if borrow {
		if r, ok := d.reader.(*bufio.Reader); ok && n <= r.Size() && n > 0 {
			data, err := r.Peek(n)
			if err != nil {
				return nil, err
			}
			d.pending = n
			return data[:n:n], nil
		}
	}
	data := make([]byte, n)
	_, err := io.ReadFull(d.reader, data)
	return data, err
}

func (d *decoder) next() (frame, error) {
	// Peek remains valid until the next read. Consume it only after the
	// synchronous response has been flushed, including an aliased reply.
	if d.pending > 0 {
		if _, err := d.reader.(*bufio.Reader).Discard(d.pending); err != nil {
			return frame{}, err
		}
		d.pending = 0
	}
	for {
		header := d.header[:]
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
		data, err := d.payload(int(length), d.borrow && fin && op == textFrame)
		if err != nil {
			return frame{}, err
		}
		unmask(data, header[:4])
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
