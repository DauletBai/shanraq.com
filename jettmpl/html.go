package jettmpl

import (
	"errors"
	"fmt"
	"reflect"
	"shanraq.com/internal/jetescape"
	"unicode/utf8"

	shnrq "shanraq.com"
	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jethttp/tcp"
)

// HTML is an immutable, script-free template compiled for a concrete data type.
// Its zero value cannot render. It has no live bindings.
type HTML[T any] struct {
	htmlBlock
	valid bool
}

type htmlBlock struct {
	parts     []htmlPart
	tail      string
	size      int
	dynamic   bool
	traceRows uint16 // largest first list that might fit the shared trace
	listIndex int    // first direct list field plus one
}

type branch struct {
	kind            reflect.Kind
	body, otherwise htmlBlock
}

type htmlPart struct {
	literal, name string
	index         int
	link, repeat  bool
	branch        *branch
}

var errInvalidHTML = errors.New("jettmpl: invalid HTML data or output exceeds 64 KiB")

// Render returns a complete HTML body owned by the caller.
func (h *HTML[T]) Render(data T) ([]byte, error) { return h.RenderInto(nil, data) }

// RenderInto renders from offset zero. Validation finishes before dst is changed.
// Lend dst exclusively until the returned bytes have been consumed.
func (h *HTML[T]) RenderInto(dst []byte, data T) ([]byte, error) {
	return h.render(dst, nil, data)
}

// Wait for the escaped size before borrowing storage.
func htmlBuffer(dst []byte, in *shnrq.Input, size int) []byte {
	if in != nil {
		dst = tcp.BorrowHTML(in, size)
	}
	if cap(dst) < size {
		return make([]byte, 0, size)
	}
	return dst[:0]
}

func (h *HTML[T]) render(dst []byte, in *shnrq.Input, data T) ([]byte, error) {
	if h == nil || !h.valid {
		return nil, errInvalidHTML
	}
	if h.dynamic {
		return h.renderBlocks(dst, in, reflect.ValueOf(data))
	}
	return h.renderFlat(dst, in, data)
}

func (h *HTML[T]) renderFlat(dst []byte, in *shnrq.Input, data T) ([]byte, error) {
	var values [maxSlots]string
	fields := reflect.ValueOf(data)
	m, _ := any(data).(map[string]string)
	size := h.size
	for i, p := range h.parts {
		var v string
		if p.index < 0 {
			var ok bool
			if v, ok = m[p.name]; !ok {
				return nil, fmt.Errorf("jettmpl: missing field %s", p.name)
			}
		} else {
			v = fields.Field(p.index).String()
		}
		if len(v) > jethttp.MaxBody-size {
			return nil, errInvalidHTML
		}
		v, n := measureSlot(v, p.link)
		if n < 0 {
			return nil, errInvalidHTML
		}
		size += n
		if size > jethttp.MaxBody {
			return nil, errInvalidHTML
		}
		values[i] = v
	}
	out := htmlBuffer(dst, in, size)
	for i, p := range h.parts {
		out = append(out, p.literal...)
		if p.link {
			out = appendLink(out, values[i])
		} else {
			out = appendText(out, values[i])
		}
	}
	out = append(out, h.tail...)
	return out[:len(out):len(out)], nil
}

// Reply returns an independent JetHTTP response or a generic error.
func (h *HTML[T]) Reply(data T) shnrq.Reply {
	return h.ReplyInto(nil, data)
}

// ReplyInto renders at offset zero. The body may borrow dst until consumed.
// Nil or undersized destinations yield an independent response.
func (h *HTML[T]) ReplyInto(dst []byte, data T) shnrq.Reply {
	return htmlReply(h.RenderInto(dst, data))
}

// ReplyFor may borrow connection or pooled memory for GET and HEAD.
// Return the reply directly. Use Reply to retain the body.
func (h *HTML[T]) ReplyFor(in shnrq.Input, data T) shnrq.Reply {
	return htmlReply(h.render(nil, &in, data))
}

func htmlReply(body []byte, err error) shnrq.Reply {
	if err != nil {
		return tcp.HTMLFailure()
	}
	return tcp.TextPage(body, false)
}

// A root-relative ASCII URL can be checked and sized in one pass.
// Negative entries require the full policy, UTF-8 or percent handling.
var pathGrowth = func() [256]int8 {
	var growth [256]int8
	for c := range textEscape {
		if c < ' ' || c >= 127 || c == '\\' || c == '%' {
			growth[c] = -1
		} else if jetescape.Growth(byte(c)) > 0 {
			growth[c] = int8(jetescape.Growth(byte(c)))
		}
	}
	return growth
}()

// Return the value to emit and its escaped size, or -1 for invalid UTF-8.
func measureSlot(s string, link bool) (string, int) {
	if link && len(s) > 1 && s[0] == '/' && s[1] != '/' && s[len(s)-1] != ' ' {
		n, i := len(s), 1
		for ; i < len(s); i++ {
			extra := pathGrowth[s[i]]
			if extra < 0 {
				break
			}
			n += int(extra)
		}
		if i == len(s) {
			return s, n
		}
	}
	if !utf8.ValidString(s) {
		return "", -1
	}
	if !link {
		return s, escapedLen(s)
	}
	if !allowedLink(s) {
		s = "#ZgotmplZ"
	}
	return s, jetescape.Length(s)
}

func allowedLink(s string) bool              { return jetescape.Allowed(s) }
func appendLink(out []byte, s string) []byte { return jetescape.Append(out, s) }
