package jettmpl

import (
	shnrq "shanraq.com"
	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jethttp/tcp"
	"shanraq.com/internal/jetmarkup"
)

// Literal holds a checked text-only fragment from the template source.
type Literal struct{ text string }

// MustLiteral checks generated constants at initialization. Pass data to Text.
func MustLiteral(s string) Literal {
	if len(s) > jethttp.MaxBody {
		panic("jettmpl: oversized literal")
	}
	if _, err := jetmarkup.Scan(s, nil, true); err != nil {
		panic(err)
	}
	return Literal{s}
}

// Builder is a single-use response owned by one generated page. Do not copy it.
type Builder struct {
	out                     []byte
	live, prototype, failed bool
}

// NewBuilder uses a bounded size hint. Live pages also include browser bindings.
func NewBuilder(live bool, hint int) *Builder {
	b := BuildInto(nil, live, hint)
	return &b
}

// BuildInto starts a page at offset zero. The caller lends dst exclusively
// until the response is consumed. A short buffer grows as needed.
func BuildInto(dst []byte, live bool, hint int) Builder {
	if dst == nil {
		dst = make([]byte, 0, min(max(hint, 0), jethttp.MaxBody))
	}
	b := Builder{live: live, out: dst[:0]}
	if live {
		b.write(liveHead)
	}
	return b
}

func (b *Builder) write(s string) {
	if b.failed || len(s) > jethttp.MaxBody-len(b.out) {
		b.failed = true
		return
	}
	b.out = append(b.out, s...)
}

// Static appends a checked literal.
func (b *Builder) Static(s Literal) { b.write(s.text) }

func (b *Builder) marker(prefix, name string) {
	if !jetmarkup.Field.MatchString(name) {
		b.failed = true
		return
	}
	b.write(prefix)
	b.write(name)
	b.write(`">`)
}

// Binding is the validated opening tag of a live text field.
type Binding struct{ open string }

// MustBinding prepares a constant field name once at page initialization.
func MustBinding(name string) Binding {
	if !jetmarkup.Field.MatchString(name) {
		panic("jettmpl: invalid field name")
	}
	return Binding{`<span data-jet="` + name + `">`}
}

// BoundText writes a generated field. User values always remain plain text.
func (b *Builder) BoundText(field Binding, value string) {
	if b.live {
		if field.open == "" {
			b.failed = true
			return
		}
		b.write(field.open)
	}
	b.text(value)
}

// Text escapes a single string in HTML text context.
func (b *Builder) Text(name, value string) {
	if b.live {
		b.marker(`<span data-jet="`, name)
	}
	b.text(value)
}

func (b *Builder) text(value string) {
	if b.failed || len(value) > jethttp.MaxBody-len(b.out) {
		b.failed = true
		return
	}
	// A single escaped byte expands to at most maxEscape bytes. Only
	// count actual replacements when the worst case would exceed the cap.
	if len(value) > (jethttp.MaxBody-len(b.out))/maxEscape && escapedLen(value) > jethttp.MaxBody-len(b.out) {
		b.failed = true
		return
	}
	var ok bool
	b.out, ok = appendChecked(b.out, value)
	if !ok {
		b.failed = true
		return
	}
	if b.live {
		b.write("</span>")
	}
}

// Branch emits only the selected branch for real data. The empty prototype
// carries both shapes for client updates and never receives an actual row.
func (b *Builder) Branch(name string, value, when bool) bool {
	if b.failed {
		return false
	}
	if !b.prototype {
		return value == when
	}
	if when {
		b.marker(`<template data-jet-if="`, name)
	} else {
		b.marker(`<template data-jet-unless="`, name)
	}
	return true
}

// EndBranch closes a selected branch.
func (b *Builder) EndBranch() {
	if b.prototype {
		b.write("</template>")
	}
}

// List binds at most 512 rows. A live list includes an inert, empty blueprint
// so the first row can be added even when the initial result is empty.
func List[T any](b *Builder, name string, items []T, render func(*Builder, T)) {
	Rows(b, name, items, func(item T) { render(b, item) })
}

// Rows is the generated loop. Capturing the local builder instead of passing
// its address through a callback lets the compiler keep it on the stack.
func Rows[T any](b *Builder, name string, items []T, render func(T)) {
	if b.failed || b.prototype || len(items) > 512 {
		b.failed = true
		return
	}
	if b.live {
		b.marker(`<div data-jet-list="`, name)
		b.write("<template>")
		b.prototype = true
		var empty T
		render(empty)
		b.prototype = false
		b.write("</template>")
	}
	for _, item := range items {
		if b.failed {
			return
		}
		if b.live {
			b.write("<div data-jet-row>")
		}
		render(item)
		if b.live {
			b.write("</div>")
		}
	}
	if b.live {
		b.write("</div>")
	}
}

// Finish transfers ownership once. No partial response escapes on error.
func (b *Builder) Finish() shnrq.Reply {
	if b.live {
		b.write(liveScript)
	}
	if b.failed || b.prototype {
		return tcp.HTMLFailure()
	}
	b.failed = true
	out := b.out
	b.out = nil
	return tcp.TextPage(out[:len(out):len(out)], b.live)
}
