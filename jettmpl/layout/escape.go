package layout

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"

	"shanraq.com/internal/jetescape"
)

var invalid = errors.New("unsupported interpolation context")
var escapes = strings.NewReplacer("&", "&amp;", "'", "&#39;", `"`, "&#34;", "<", "&lt;", ">", "&gt;", "+", "&#43;", "\x00", "\uFFFD")

func HTMLEscapeString(s string) string { return escapes.Replace(s) }

type renderer struct {
	out    strings.Builder
	values []any
}

func (r *renderer) take() any { v := r.values[0]; r.values = r.values[1:]; return v }

func (r *renderer) text(s string, markup bool) string {
	if !strings.ContainsRune(s, 0) {
		return s
	}
	var b strings.Builder
	for {
		before, after, found := strings.Cut(s, "\x00")
		b.WriteString(before)
		if !found {
			return b.String()
		}
		v := r.take()
		if h, ok := v.(HTML); markup && ok {
			b.WriteString(string(h))
		} else if v != nil {
			b.WriteString(HTMLEscapeString(fmt.Sprint(v)))
		}
		s = after
	}
}

func (r *renderer) attribute(key, s string) (string, error) {
	if !strings.ContainsRune(s, 0) {
		return s, nil
	}
	v := r.text(s, false)
	switch key {
	case "href", "src", "action", "formaction", "poster", "cite":
		raw := html.UnescapeString(v)
		if !jetescape.Allowed(raw) {
			return "#ZgotmplZ", nil
		}
		return string(jetescape.Append(nil, raw)), nil
	case "id", "name", "class", "title", "alt", "value", "content", "placeholder", "lang", "for", "min", "max", "step", "width", "height", "points", "cx", "cy", "stroke-dasharray", "stroke-dashoffset", "d", "x", "y", "datetime", "tabindex", "role", "dir", "rows", "cols":
	default:
		if !strings.HasPrefix(key, "aria-") && !strings.HasPrefix(key, "data-") {
			return "", invalid
		}
	}
	return v, nil
}

const space = " \t\r\n\f"

func (r *renderer) tag(s string) (string, error) {
	for {
		i := strings.IndexAny(s, `"'<>`)
		if i < 0 || s[i] == '<' || strings.ContainsRune(s[:i], 0) {
			return "", invalid
		}
		q := s[i]
		r.out.WriteString(s[:i+1])
		if q == '>' {
			return s[i+1:], nil
		}
		before := strings.TrimRight(s[:i], space)
		body, after, ok := strings.Cut(s[i+1:], string(q))
		if !ok {
			return "", invalid
		}
		if strings.ContainsRune(body, 0) {
			if !strings.HasSuffix(before, "=") {
				return "", invalid
			}
			before = strings.TrimRight(before[:len(before)-1], space)
			k := strings.LastIndexAny(before, space)
			if k < 0 {
				return "", invalid
			}
			v, e := r.attribute(strings.ToLower(before[k+1:]), body)
			if e != nil {
				return "", e
			}
			body = v
		}
		r.out.WriteString(body)
		r.out.WriteByte(q)
		s = after
	}
}

func (r *renderer) render(s string) error {
	for len(s) > 0 {
		text, tail, ok := strings.Cut(s, "<")
		r.out.WriteString(r.text(text, true))
		if !ok {
			break
		}
		if strings.HasPrefix(tail, "!--") {
			comment, after, ok := strings.Cut(tail, "-->")
			if !ok || strings.ContainsRune(comment, 0) {
				return invalid
			}
			r.out.WriteString("<" + comment + "-->")
			s = after
			continue
		}
		n := strings.IndexAny(tail, space+"/>")
		if n < 0 {
			return invalid
		}
		name := strings.ToLower(tail[:n])
		if name == "" && !strings.HasPrefix(tail, "/") {
			return invalid
		}
		r.out.WriteByte('<')
		var err error
		original := tail
		s, err = r.tag(tail)
		if err != nil {
			return err
		}
		tag := original[:len(original)-len(s)]
		if strings.ContainsRune(tag, 0) {
			switch name {
			case "script", "style", "base", "iframe", "embed", "object":
				return invalid
			case "meta":
				if strings.Contains(strings.ToLower(tag), "http-equiv") {
					return invalid
				}
			}
		}
		switch name {
		case "script", "style", "textarea", "title", "iframe", "noscript", "xmp", "noembed", "noframes":
			end := "</" + name + ">"
			body, rest, ok := strings.Cut(s, end)
			if !ok {
				return invalid
			}
			if strings.ContainsRune(body, 0) {
				switch {
				case name == "title" || name == "textarea":
					body = r.text(body, false)
				case name == "script" && strings.HasPrefix(tail, `script type="application/ld+json">`) && body == "\x00":
					b, e := json.Marshal(r.take())
					if e != nil {
						return e
					}
					body = string(b)
				default:
					return invalid
				}
			}
			r.out.WriteString(body)
			r.out.WriteString(end)
			s = rest
		}
	}
	return nil
}
