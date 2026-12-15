package proxy

import (
	"bytes"
	"testing"
)

func TestCopyBufferLimit(t *testing.T) {
	p := make(Buffers, 1)
	b := p.Get()
	if len(b) != 32<<10 {
		t.Fatal(len(b))
	}
	b[0] = 1
	p.Put(b)
	p.Put(make([]byte, len(b)))
	if len(p) != 1 || !bytes.Equal(p.Get(), b) {
		t.Fatal("buffer not retained")
	}
}
