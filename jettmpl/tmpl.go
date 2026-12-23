// Package jettmpl renders small, typed HTML pages for JetHTTP.
// Templates are trusted build inputs. Compile supports live text bindings.
// CompileHTML and CompileLayout support a restricted set of attributes and links.
package jettmpl

import (
	"embed"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	shnrq "shanraq.com"
	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jethttp/tcp"
	"shanraq.com/internal/jetmarkup"
)

// Client provides the optional browser script for view.Static.
//
//go:embed tmpl.js
var Client embed.FS

const maxSlots = 64
const liveHead = `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">`
const liveScript = `<script defer src="/static/tmpl.js"></script><script defer src="/static/jet.js"></script>`

type slot struct {
	literal string
	index   int
	marker  string
}

// Page is immutable and safe for concurrent rendering.
type Page struct {
	slots          []slot
	fields         []string
	tail           string
	size, liveSize int
}

// Fields returns distinct arguments in first appearance order.
func (p *Page) Fields() []string { return slices.Clone(p.fields) }

// Compile accepts balanced, attribute-free tags and {{.Field}} text slots.
func Compile(source string) (*Page, error) {
	if len(source) > jethttp.MaxBody || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return nil, errors.New("jettmpl: invalid source encoding or size")
	}
	p := new(Page)
	var stack []string
	for {
		literal, rest, found := strings.Cut(source, "{{")
		if strings.Contains(literal, "}}") {
			return nil, errors.New("jettmpl: unexpected delimiter")
		}
		var err error
		stack, err = jetmarkup.Scan(literal, stack, false)
		if err != nil {
			return nil, err
		}
		p.size += len(literal)
		if !found {
			p.tail = literal
			break
		}
		key, next, ok := strings.Cut(rest, "}}")
		if !ok || !strings.HasPrefix(key, ".") || !jetmarkup.Field.MatchString(key[1:]) || len(p.slots) >= maxSlots {
			return nil, errors.New("jettmpl: expected up to 64 {{.Field}} slots")
		}
		key = key[1:]
		i := slices.Index(p.fields, key)
		if i < 0 {
			i = len(p.fields)
			p.fields = append(p.fields, key)
		}
		marker := `<span data-jet="` + key + `">`
		p.slots = append(p.slots, slot{literal, i, marker})
		p.liveSize += len(marker) + len("</span>")
		source = next
	}
	if len(stack) != 0 || len(p.slots) == 0 {
		return nil, errors.New("jettmpl: close all tags and include a field")
	}
	p.liveSize += p.size + len(liveHead) + len(liveScript)
	return p, nil
}

// MustCompile is for validated build-time constants.
func MustCompile(source string) *Page {
	p, err := Compile(source)
	if err != nil {
		panic(err)
	}
	return p
}

// Reply returns a script-free page, with arguments in Fields order.
func (p *Page) Reply(values ...string) shnrq.Reply { return p.render(nil, false, values) }

// Live adds span bindings and loads the binding helper and same-origin jet.js.
func (p *Page) Live(values ...string) shnrq.Reply { return p.render(nil, true, values) }

// Only HTML text nodes reach this table. FuzzTextEquivalence checks the
// replacements against Go's contextual escaper, including NUL and '+'.
var textEscape = [256]string{
	0:    "\uFFFD",
	'"':  "&#34;",
	'&':  "&amp;",
	'\'': "&#39;",
	'+':  "&#43;",
	'<':  "&lt;",
	'>':  "&gt;",
}

var maxEscape = func() int {
	n := 1
	for _, replacement := range textEscape {
		n = max(n, len(replacement))
	}
	return n
}()

func escapedLen(value string) int {
	n := len(value)
	for j := 0; j < len(value); j++ {
		if size := len(textEscape[value[j]]); size != 0 {
			n += size - 1
		}
	}
	return n
}

// Classify ASCII syntax bytes and UTF-8 leads in a compact lookup table.
// The first non-ASCII byte delegates validation of the remaining suffix
// to the standard scanner. Continuation bytes cannot escape this check.
var special = func() [256]bool {
	var t [256]bool
	for c, escape := range textEscape {
		t[c] = c >= utf8.RuneSelf || escape != ""
	}
	return t
}()

func appendChecked(out []byte, v string) ([]byte, bool) {
	start := 0
	for j := 0; j < len(v); j++ {
		c := v[j]
		if !special[c] {
			continue
		}
		if c >= utf8.RuneSelf {
			if !utf8.ValidString(v[j:]) {
				return nil, false
			}
			return appendText(out, v[start:]), true
		}
		out = append(out, v[start:j]...)
		out = append(out, textEscape[c]...)
		start = j + 1
	}
	return append(out, v[start:]...), true
}

func appendText(out []byte, v string) []byte {
	start := 0
	for j := 0; j < len(v); j++ {
		if replacement := textEscape[v[j]]; replacement != "" {
			out = append(out, v[start:j]...)
			out = append(out, replacement...)
			start = j + 1
		}
	}
	return append(out, v[start:]...)
}

// ReplyInto borrows dst from offset zero until the response is consumed.
func (p *Page) ReplyInto(dst []byte, values ...string) shnrq.Reply {
	return p.render(dst, false, values)
}

// LiveInto is Live with the same buffer lifetime as ReplyInto.
func (p *Page) LiveInto(dst []byte, values ...string) shnrq.Reply {
	return p.render(dst, true, values)
}

func (p *Page) render(dst []byte, live bool, values []string) shnrq.Reply {
	if p == nil || len(p.slots) == 0 || len(values) != len(p.fields) {
		return tcp.HTMLFailure()
	}
	size := p.size
	if live {
		size = p.liveSize
	}
	// Count expanded bytes before allocating, including repeated slots.
	for _, s := range p.slots {
		v := values[s.index]
		if len(v) > jethttp.MaxBody-size || !utf8.ValidString(v) {
			return tcp.HTMLFailure()
		}
		size += escapedLen(v)
		if size > jethttp.MaxBody {
			return tcp.HTMLFailure()
		}
	}
	out := dst[:0]
	if cap(out) < size {
		out = make([]byte, 0, size)
	}
	if live {
		out = append(out, liveHead...)
	}
	for _, s := range p.slots {
		out = append(out, s.literal...)
		if live {
			out = append(out, s.marker...)
		}
		out = appendText(out, values[s.index])
		if live {
			out = append(out, "</span>"...)
		}
	}
	out = append(out, p.tail...)
	if live {
		out = append(out, liveScript...)
	}
	return tcp.TextPage(out[:len(out):len(out)], live)
}
