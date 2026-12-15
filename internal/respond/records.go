package respond

import (
	"encoding/json/jsontext"
	"net/http"
	"reflect"
	"strconv"
	"sync"
)

// Only plain, explicitly named scalar fields qualify. Leave all other
// representations (including custom methods and tag options) to json/v2.
type field struct {
	key           string
	parent, index int
	kind          reflect.Kind
}

type plan struct {
	shape  reflect.Kind
	fields []field
}

func recordPlan(t reflect.Type) *plan {
	p := &plan{shape: t.Kind()}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice:
		if reflect.PointerTo(t).NumMethod() != 0 {
			return nil
		}
		t = t.Elem()
	}
	if !p.addFields(t, -1, make(map[string]bool)) || len(p.fields) == 0 {
		return nil
	}
	return p
}

func (p *plan) addFields(t reflect.Type, parent int, names map[string]bool) bool {
	if t.Kind() != reflect.Struct || reflect.PointerTo(t).NumMethod() != 0 {
		return false
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			return false
		}
		// Generated resources embed their writable input in a model.
		if f.Anonymous {
			if parent >= 0 || f.Tag != "" || !p.addFields(f.Type, i, names) {
				return false
			}
			continue
		}
		name := f.Tag.Get("json")
		if name == "" || names[name] || f.Type.PkgPath() != "" {
			return false
		}
		for _, c := range name {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
				return false
			}
		}
		switch f.Type.Kind() {
		case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		default:
			return false
		}
		prefix := "{"
		if len(p.fields) > 0 {
			prefix = ","
		}
		key := prefix + `"` + name + `":`
		names[name] = true
		p.fields = append(p.fields, field{key, parent, i, f.Type.Kind()})
	}
	return true
}

// Common short strings fit in the existing buffer and need no escaping.
// Delegate all other cases, including UTF-8 validation, to jsontext.
func quoteField(dst []byte, text string) ([]byte, error) {
	if len(text) <= 32 && cap(dst)-len(dst) >= len(text)+2 {
		for i := 0; i < len(text); i++ {
			c := text[i]
			if c < ' ' || c >= '\x7f' || c == '"' || c == '\\' {
				return jsontext.AppendQuote(dst, text)
			}
		}
		dst = append(dst, '"')
		dst = append(dst, text...)
		return append(dst, '"'), nil
	}
	return jsontext.AppendQuote(dst, text)
}

func (p *plan) appendRecord(dst []byte, v reflect.Value) []byte {
	for _, f := range p.fields {
		if len(dst) > maxBufferCap {
			return nil
		}
		dst = append(dst, f.key...)
		x := v
		if f.parent >= 0 {
			x = x.Field(f.parent)
		}
		x = x.Field(f.index)
		switch f.kind {
		case reflect.String:
			text := x.String()
			if len(text) > maxBufferCap-len(dst) {
				return nil
			}
			var err error
			dst, err = quoteField(dst, text)
			if err != nil {
				return nil
			}
		case reflect.Bool:
			dst = strconv.AppendBool(dst, x.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			dst = strconv.AppendInt(dst, x.Int(), 10)
		default:
			dst = strconv.AppendUint(dst, x.Uint(), 10)
		}
	}
	return append(dst, '}')
}

func (p *plan) appendValue(dst []byte, v reflect.Value) []byte {
	switch p.shape {
	case reflect.Slice:
		dst = append(dst, '[')
		for i := range v.Len() {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = p.appendRecord(dst, v.Index(i))
			if dst == nil {
				return nil
			}
		}
		return append(dst, ']')
	case reflect.Pointer:
		if v.IsNil() {
			return append(dst, "null"...)
		}
		v = v.Elem()
	}
	return p.appendRecord(dst, v)
}

var scratch = sync.Pool{New: func() any {
	b := make([]byte, 0, 256)
	return &b
}}

// No byte reaches the client until all strings have passed UTF-8 validation.
// A nil result asks the caller to retry with the full json/v2 encoder.
func (p *plan) write(w http.ResponseWriter, status int, v reflect.Value) bool {
	b := scratch.Get().(*[]byte)
	body := p.appendValue(*b, v)
	if body != nil {
		Write(w, status, "application/json", body)
		if cap(body) <= maxBufferCap {
			*b = body[:0]
		}
	}
	scratch.Put(b)
	return body != nil
}
