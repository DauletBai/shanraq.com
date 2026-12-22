package respond

import (
	"encoding/binary"
	"encoding/json/jsontext"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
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
	shape     reflect.Kind
	fields    []field
	minRecord int
}

func (p *plan) prepareList() *plan {
	if p.shape == reflect.Slice {
		p.minRecord = 1 // closing brace, opening brace is part of the first key
		for _, f := range p.fields {
			p.minRecord += len(f.key) + 1 // at least one digit
			switch f.kind {
			case reflect.String:
				p.minRecord++ // two quotes
			case reflect.Bool:
				p.minRecord += 3 // true
			}
		}
	}
	return p
}

// A registered model often serves detail, list and mutation routes.
// Cache immutable field metadata only, never values or endpoint state.
// Queries happen at registration, outside the request path.
var recordFields sync.Map // reflect.Type -> []field

func recordPlan(t reflect.Type) *plan {
	shape := t.Kind()
	switch shape {
	case reflect.Pointer, reflect.Slice:
		if reflect.PointerTo(t).NumMethod() != 0 {
			return nil
		}
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	if fields, ok := recordFields.Load(t); ok {
		return (&plan{shape: shape, fields: fields.([]field)}).prepareList()
	}
	p := &plan{shape: shape}
	if !p.addFields(t, -1, make(map[string]bool)) || len(p.fields) == 0 {
		return nil
	}
	// Concurrent registration may compile the same fields twice.
	// Only publish a complete, validated plan.
	fields, _ := recordFields.LoadOrStore(t, p.fields)
	p.fields = fields.([]field)
	return p.prepareList()
}

func (p *plan) addFields(t reflect.Type, parent int, names map[string]bool) bool {
	if t.Kind() != reflect.Struct || reflect.PointerTo(t).NumMethod() != 0 {
		return false
	}
	if parent < 0 && t.NumField() > 1 {
		p.fields = make([]field, 0, min(16, t.NumField()))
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

// Keep the short, common case inline and delegate escaping to jsontext.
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
	if len(text) >= 64 && cap(dst)-len(dst) >= len(text)+2 {
		return quoteLong(dst, text)
	}
	return jsontext.AppendQuote(dst, text)
}

func quoteLong(dst []byte, text string) ([]byte, error) {
	n := asciiPrefix(text)
	if n == len(text) {
		dst = append(dst, '"')
		dst = append(dst, text...)
		return append(dst, '"'), nil
	}
	if n == 0 {
		return jsontext.AppendQuote(dst, text)
	}
	// Reserve n bytes before the quoted suffix. The prefix then replaces
	// its opening quote. Preserve the standard error for the full input.
	start := len(dst)
	body, err := jsontext.AppendQuote(dst[:start+n], text[n:])
	if err != nil {
		return jsontext.AppendQuote(dst, text)
	}
	body[start] = '"'
	copy(body[start+1:], text[:n])
	return body, nil
}

// Return a prefix that needs no JSON escaping. Stop before the first
// suspect word so the suffix always starts at a UTF-8 boundary.
func asciiPrefix(text string) int {
	// For ASCII, subtracting a space sets the high bit of the first
	// control byte. A borrow can only follow an already rejected byte.
	const high = 0x8080808080808080
	const spaces = 0x2020202020202020
	i := 0
	for ; i+8 <= len(text); i += 8 {
		word := binary.LittleEndian.Uint64([]byte(text[i : i+8]))
		if (word|(word-spaces))&high != 0 {
			break
		}
	}
	if len(text)-i < 8 {
		for i < len(text) && text[i] >= ' ' && text[i] < 0x80 {
			i++
		}
	}
	if j := strings.IndexByte(text[:i], '"'); j >= 0 {
		i = j
	}
	if j := strings.IndexByte(text[:i], '\\'); j >= 0 {
		i = j
	}
	return i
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
		// Reserve only bytes the list is guaranteed to need. Check the
		// bound before multiplying, including separators and both brackets.
		if n := v.Len(); n > 0 {
			if n > (maxBufferCap-len(dst)-1)/(p.minRecord+1) {
				return nil
			}
			dst = slices.Grow(dst, 1+n*(p.minRecord+1))
		}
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
