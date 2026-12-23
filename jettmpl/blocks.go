package jettmpl

import (
	"reflect"
	"sync/atomic"

	shnrq "shanraq.com"
	"shanraq.com/internal/jethttp"
)

// Bound the total work even when nested lists produce no visible text.
const maxRows = 512

// Count only values that are guaranteed to be recorded for every row.
// Ignoring conditional slots can overestimate capacity, so render still
// checks both trace lengths before replay.
func (b *htmlBlock) traceRowLimit() uint16 {
	for _, p := range b.parts {
		if p.branch == nil || p.branch.kind != reflect.Slice {
			continue
		}
		values := 0
		for _, part := range p.branch.body.parts {
			if part.branch == nil && !part.repeat {
				values++
			}
		}
		return uint16(len(traces[0].values) / max(1, values))
	}
	return maxRows
}

// Inspect only selected branches before writing to the caller's buffer.
// The data, including slices, must stay unchanged for both passes.
func (b *htmlBlock) renderBlocks(dst []byte, in *shnrq.Input, data reflect.Value) ([]byte, error) {
	// Use the first direct list as a hint only. Nested lists and branches
	// can exceed any estimate, in which case we still validate every slot.
	if b.listIndex != 0 {
		n := data.Field(b.listIndex - 1).Len()
		if n > maxRows {
			return nil, errInvalidHTML
		}
		if n > 32 {
			if n > int(b.traceRows) {
				// Replay cannot fit. Skip borrowing, populating and clearing
				// a large trace, even when all shared slots are occupied.
				return renderLocal[[0]string, [0]uint16](b, dst, in, data)
			}
			if slot := borrowTrace(); slot != nil {
				defer slot.release()
				return slot.render(b, dst, in, data)
			}
			if n > 128 {
				return renderLocal[[1024]string, [1024]uint16](b, dst, in, data)
			}
			return renderLocal[[256]string, [256]uint16](b, dst, in, data)
		}
	}
	return renderLocal[[64]string, [64]uint16](b, dst, in, data)
}

// Keep the large trace off the stack of each connection. A busy slot
// never makes another render wait. The fallback is local to its caller.
type largeRender = blockRender[[1024]string, [1024]uint16]

type traceSlot struct {
	// Other cores poll busy while the owner writes the trace. Keep the
	// flag off the cache lines of both this render and its neighbour.
	_    [128]byte
	busy atomic.Bool
	_    [128]byte
	largeRender
}

var traces [8]traceSlot

func borrowTrace() *traceSlot {
	for i := range traces {
		t := &traces[i]
		if !t.busy.Load() && t.busy.CompareAndSwap(false, true) {
			return t
		}
	}
	return nil
}

func (t *traceSlot) release() {
	clear(t.values[:min(t.valuePos, len(t.values))])
	t.out = nil
	t.size, t.rows, t.valuePos, t.countPos = 0, 0, 0, 0
	t.readValue, t.readCount = 0, 0
	t.busy.Store(false)
}

func renderLocal[V valueSlots, C countSlots](b *htmlBlock, dst []byte, in *shnrq.Input, data reflect.Value) ([]byte, error) {
	var s blockRender[V, C]
	return s.render(b, dst, in, data)
}

// Counts store loop lengths and 0/1 choices.
type valueSlots interface {
	[0]string | [64]string | [256]string | [1024]string
}
type countSlots interface {
	[0]uint16 | [64]uint16 | [256]uint16 | [1024]uint16
}

func (s *blockRender[V, C]) render(b *htmlBlock, dst []byte, in *shnrq.Input, data reflect.Value) ([]byte, error) {
	if !s.walk(b, data) {
		return nil, errInvalidHTML
	}
	dst = htmlBuffer(dst, in, s.size)
	if s.size == 0 {
		return dst[:0:0], nil
	}
	s.out = dst[:0]
	if s.valuePos <= len(s.values) && s.countPos <= len(s.counts) {
		s.emit(b)
		return s.out[:len(s.out):len(s.out)], nil
	}
	// The trace was too short. The full preflight succeeded, so use the
	// original traversal to emit the entire page without growing the trace.
	s.rows = 0
	if !s.walk(b, data) {
		return nil, errInvalidHTML
	}
	return s.out[:len(s.out):len(s.out)], nil
}

type blockRender[V valueSlots, C countSlots] struct {
	out                  []byte // nil during preflight
	size, rows           int
	values               V
	counts               C
	valuePos, countPos   int
	readValue, readCount int
}

func (s *blockRender[V, C]) walk(b *htmlBlock, data reflect.Value) bool {
	if s.out == nil {
		s.size += b.size
		if s.size > jethttp.MaxBody {
			return false
		}
	}
	var previous int
	for i := range b.parts {
		p := &b.parts[i]
		if s.out != nil {
			s.out = append(s.out, p.literal...)
		}
		if s.out == nil && p.repeat {
			s.size += previous
			if s.size > jethttp.MaxBody {
				return false
			}
			continue
		}
		field := data.Field(p.index)
		if p.branch != nil {
			if !s.expand(p.branch, field, data) {
				return false
			}
			continue
		}
		v := field.String()
		if s.out == nil {
			if len(v) > jethttp.MaxBody-s.size {
				return false
			}
			v, previous = measureSlot(v, p.link)
			if previous < 0 {
				return false
			}
			if s.valuePos < len(s.values) {
				s.values[s.valuePos] = v
			}
			s.valuePos++
			s.size += previous
			if s.size > jethttp.MaxBody {
				return false
			}
		} else if p.link {
			if !allowedLink(v) {
				v = "#ZgotmplZ"
			}
			s.out = appendLink(s.out, v)
		} else {
			s.out = appendText(s.out, v)
		}
	}
	if s.out != nil {
		s.out = append(s.out, b.tail...)
	}
	return true
}

func (s *blockRender[V, C]) expand(b *branch, field, parent reflect.Value) bool {
	n := 1
	switch b.kind {
	case reflect.Bool:
		if !field.Bool() {
			n = 0
		}
	case reflect.Slice:
		n = field.Len()
		if n > maxRows-s.rows {
			return false
		}
		s.rows += n
	case reflect.Struct:
		return s.walk(&b.body, field)
	}
	if s.out == nil {
		if s.countPos < len(s.counts) {
			s.counts[s.countPos] = uint16(n)
		}
		s.countPos++
	}
	if n == 0 {
		return s.walk(&b.otherwise, parent)
	}
	if b.kind == reflect.Bool {
		return s.walk(&b.body, parent)
	}
	for i := 0; i < n; i++ {
		if !s.walk(&b.body, field.Index(i)) {
			return false
		}
	}
	return true
}

// Replay the preflight in the same order without looking up fields or
// evaluating conditions again. Only selected branches consumed slots.
func (s *blockRender[V, C]) emit(b *htmlBlock) {
	var start, end int
	for i := range b.parts {
		p := &b.parts[i]
		s.out = append(s.out, p.literal...)
		if branch := p.branch; branch != nil {
			n := 1
			if branch.kind != reflect.Struct {
				n = int(s.counts[s.readCount])
				s.readCount++
			}
			if n == 0 {
				s.emit(&branch.otherwise)
			}
			for range n {
				s.emit(&branch.body)
			}
			continue
		}
		if p.repeat {
			s.out = append(s.out, s.out[start:end]...)
			continue
		}
		v := s.values[s.readValue]
		s.readValue++
		start = len(s.out)
		if p.link {
			s.out = appendLink(s.out, v)
		} else {
			s.out = appendText(s.out, v)
		}
		end = len(s.out)
	}
	s.out = append(s.out, b.tail...)
}
