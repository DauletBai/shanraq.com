package jettmpl

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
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

// A link is the entire quoted attribute, never a URL suffix or query component.
// Do not accept network-path references, backslashes or hidden control bytes.
func allowedLink(s string) bool {
	if strings.TrimSpace(s) != s || strings.HasPrefix(s, "//") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] == 127 || s[i] == '\\' {
			return false
		}
	}
	// A leading slash already precedes any possible scheme delimiter.
	if strings.HasPrefix(s, "/") {
		return true
	}
	scheme, rest, found := strings.Cut(s, ":")
	if !found || strings.Contains(scheme, "/") {
		return true
	}
	if strings.EqualFold(scheme, "mailto") {
		return rest != ""
	}
	if !strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http") {
		return false
	}
	host, ok := strings.CutPrefix(rest, "//")
	return ok && host != "" && !strings.ContainsAny(host[:1], "/?# ")
}

// Preserve URL separators, then HTML-escape the quoted attribute. A percent
// is preserved only as the first byte of an existing percent escape.
var linkEscape = func() [256]string {
	const hex = "0123456789abcdef"
	var table [256]string
	for i := range table {
		if strings.IndexByte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-._~!#$&*+,/:;=?@[]", byte(i)) >= 0 {
			table[i] = textEscape[i]
		} else {
			table[i] = string([]byte{'%', hex[i>>4], hex[i&15]})
		}
	}
	return table
}()

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func percentEncoded(s string, i int) bool {
	return s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2])
}

// A root-relative ASCII URL can be checked and sized in one pass.
// Negative entries require the full policy, UTF-8 or percent handling.
var pathGrowth = func() [256]int8 {
	var growth [256]int8
	for c, replacement := range linkEscape {
		if c < ' ' || c >= 127 || c == '\\' || c == '%' {
			growth[c] = -1
		} else if replacement != "" {
			growth[c] = int8(len(replacement) - 1)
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
	return s, linkLen(s)
}

func linkLen(s string) int {
	n := len(s)
	for i := 0; i < len(s); i++ {
		if r := linkEscape[s[i]]; r != "" && !percentEncoded(s, i) {
			n += len(r) - 1
		}
	}
	return n
}

func appendLink(out []byte, s string) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		if r := linkEscape[s[i]]; r != "" && !percentEncoded(s, i) {
			out = append(out, s[start:i]...)
			out = append(out, r...)
			start = i + 1
		}
	}
	return append(out, s[start:]...)
}
