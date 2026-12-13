package realtime

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func masked(op byte, body string) []byte {
	mask := []byte{1, 2, 3, 4}
	wire := append([]byte{op, 0x80 | byte(len(body))}, mask...)
	for i := range len(body) {
		wire = append(wire, body[i]^mask[i%4])
	}
	return wire
}

func TestFragmentation(t *testing.T) {
	r := bytes.NewReader(bytes.Join([][]byte{masked(1, "\xe2"), masked(137, "ping"), masked(128, "\x82\xac")}, nil))
	d := decoder{reader: r, limit: 3}
	for i, want := range []string{"ping", "€"} {
		f, err := d.next()
		if err != nil || string(f.data) != want || f.op != []byte{9, 1}[i] {
			t.Fatal(f, err)
		}
	}
}

func TestFrameValidation(t *testing.T) {
	for _, tc := range []struct {
		wire []byte
		code uint16
	}{
		{[]byte{129, 0}, 1002}, {masked(128, ""), 1002}, {masked(130, ""), 1003},
		{masked(193, ""), 1002}, {masked(9, ""), 1002}, {masked(129, "\xff"), 1007},
		{masked(136, "x"), 1002}, {masked(136, "\x03\xe8\xff"), 1007},
		{masked(136, "\x03\xed"), 1002}, {masked(129, "abcde"), 1009},
		{append(masked(1, "abc"), masked(128, "de")...), 1009},
		{[]byte{129, 254, 0, 1}, 1002}, {[]byte{129, 255, 128, 0, 0, 0, 0, 0, 0, 0}, 1002},
	} {
		d := decoder{reader: bytes.NewReader(tc.wire), limit: 4}
		f, err := d.next()
		if err != nil || f.op != 8 || len(f.data) != 2 || binary.BigEndian.Uint16(f.data) != tc.code {
			t.Errorf("%x: %v %v", tc.wire, f, err)
		}
	}
}

func readFrame(r io.Reader) (frame, error) {
	var head [8]byte
	if _, err := io.ReadFull(r, head[:2]); err != nil {
		return frame{}, err
	}
	op := head[0] & 15
	n := int(head[1])
	if n == 126 || n == 127 {
		size := 2
		if n == 127 {
			size = 8
		}
		clear(head[:])
		if _, err := io.ReadFull(r, head[8-size:]); err != nil {
			return frame{}, err
		}
		n = int(binary.BigEndian.Uint64(head[:]))
	}
	data := make([]byte, n)
	_, err := io.ReadFull(r, data)
	return frame{op, data}, err
}

func TestExtendedLengths(t *testing.T) {
	for _, n := range []int{0, 125, 126, 65535, 65536} {
		var out bytes.Buffer
		payload := bytes.Repeat([]byte{'x'}, n)
		if err := writeFrame(bufio.NewWriter(&out), frame{1, payload}); err != nil {
			t.Fatal(err)
		}
		f, err := readFrame(&out)
		if err != nil || f.op != 1 || !bytes.Equal(payload, f.data) {
			t.Fatal(n, err)
		}
	}
}

func TestFrameBudget(t *testing.T) {
	d := decoder{reader: bytes.NewReader(append(masked(1, "a"), masked(128, "b")...)), limit: 64, maxFrames: 1}
	f, err := d.next()
	if err != nil || f.op != closeFrame || binary.BigEndian.Uint16(f.data) != 1008 {
		t.Fatal(f, err)
	}
}
