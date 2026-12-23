package jettmpl

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jetmarkup"
)

// CompileHTML compiles trusted HTML with {{.Field}} text and whole, double-
// quoted attribute values. T is a struct with direct exported fields (string for slots, bool for
// if, []struct for range) or map[string]string for flat slots. Unsupported contexts fail at startup.
func CompileHTML[T any](source string) (*HTML[T], error) {
	return compileHTML[T](source, nil)
}

// CompileLayout inserts content once at {{template "content" .}}. Other calls
// like {{template "partials/header" .}} load partials/header.html from files.
// Pass . for the current scope or .Field for a struct component.
// Each fragment and branch must balance independently. Only referenced files are read.
func CompileLayout[T any](layout, content string, files fs.FS) (*HTML[T], error) {
	return compileHTML[T](layout, &includes{content: content, files: files, cache: make(map[string]string)})
}

type includes struct {
	content string
	used    bool
	files   fs.FS
	cache   map[string]string
	path    []string
}

type compiler struct {
	h            *htmlBlock
	scope        reflect.Type
	slots, depth int
	literal      strings.Builder
	includes     *includes
	budget       int
}

func compileHTML[T any](source string, inc *includes) (*HTML[T], error) {
	t := reflect.TypeFor[T]()
	if t.Kind() != reflect.Struct && t != reflect.TypeFor[map[string]string]() {
		return nil, errors.New("jettmpl: expected struct or map[string]string")
	}
	h := new(HTML[T])
	c := compiler{h: &h.htmlBlock, scope: t, includes: inc, budget: jethttp.MaxBody}
	if err := c.fragment(source, true); err != nil {
		return nil, err
	}
	if inc != nil && !inc.used {
		return nil, errors.New("jettmpl: layout requires content")
	}
	c.finish()
	if h.listIndex != 0 {
		h.traceRows = h.traceRowLimit()
	}
	h.valid = true
	return h, nil
}

func (c *compiler) finish() {
	c.h.tail = c.literal.String()
	c.h.size += c.literal.Len()
	c.literal.Reset()
}

func (c *compiler) add(p htmlPart) {
	// Adjacent text slots in one dynamic block share the same escaped bytes.
	// Links have their own URL policy and raw input length check.
	if n := len(c.h.parts); n > 0 && p.index >= 0 && p.branch == nil && !p.link {
		prev := &c.h.parts[n-1]
		p.repeat = prev.branch == nil && prev.index == p.index && !prev.link
	}
	p.literal = c.literal.String()
	c.h.parts = append(c.h.parts, p)
	c.h.size += c.literal.Len()
	c.literal.Reset()
}

func (c *compiler) lookup(key string) (reflect.StructField, error) {
	name, ok := strings.CutPrefix(key, ".")
	c.slots++
	if !ok || !jetmarkup.Field.MatchString(name) || c.slots > maxSlots {
		return reflect.StructField{}, errors.New("jettmpl: expected up to 64 field references")
	}
	if c.scope.Kind() == reflect.Map {
		return reflect.StructField{Name: name, Index: []int{-1}, Type: reflect.TypeFor[string]()}, nil
	}
	f, found := c.scope.FieldByName(name)
	if !found || !f.IsExported() || len(f.Index) != 1 {
		return f, fmt.Errorf("jettmpl: expected a direct exported field %s", name)
	}
	return f, nil
}

func (c *compiler) field(key string, link bool) error {
	f, err := c.lookup(key)
	if err != nil {
		return err
	}
	if f.Type != reflect.TypeFor[string]() {
		return fmt.Errorf("jettmpl: expected a string field %s", f.Name)
	}
	c.add(htmlPart{name: f.Name, index: f.Index[0], link: link})
	return nil
}

// Each branch starts with a fresh tag stack. It cannot close an outer
// element or leave a new HTML context open for the following instructions.
type frame struct {
	parent *htmlBlock
	scope  reflect.Type
	tags   []string
	branch *branch
}

func (c *compiler) enter(kind string, key string, tags []string) (frame, error) {
	if c.depth >= 16 {
		return frame{}, errors.New("jettmpl: block nesting exceeds 16")
	}
	f, err := c.lookup(key)
	if err != nil {
		return frame{}, err
	}
	b := &branch{}
	outer := frame{c.h, c.scope, tags, b}
	switch kind {
	case "if":
		if f.Type != reflect.TypeFor[bool]() {
			return frame{}, fmt.Errorf("jettmpl: if requires bool field %s", f.Name)
		}
		b.kind = reflect.Bool
	case "range":
		if f.Type.Kind() != reflect.Slice || f.Type.Elem().Kind() != reflect.Struct {
			return frame{}, fmt.Errorf("jettmpl: range requires a slice of structs %s", f.Name)
		}
		c.scope = f.Type.Elem()
		b.kind = reflect.Slice
		if c.h.listIndex == 0 {
			c.h.listIndex = f.Index[0] + 1
		}
	case "template":
		if f.Type.Kind() != reflect.Struct {
			return frame{}, fmt.Errorf("jettmpl: component expects struct %s", f.Name)
		}
		c.scope = f.Type
		b.kind = reflect.Struct
	}
	c.h.dynamic = true
	c.add(htmlPart{index: f.Index[0], branch: b})
	c.h = &b.body
	c.depth++
	return outer, nil
}

func (c *compiler) leave(f frame) {
	c.finish()
	c.depth--
	c.h, c.scope = f.parent, f.scope
}

func (c *compiler) include(key string, root bool) error {
	inc := c.includes
	name, ok := strings.CutPrefix(key, `template "`)
	name, arg, closed := strings.Cut(name, `" `)
	if inc == nil || !ok || !closed || len(inc.path) >= 16 {
		return errors.New("jettmpl: invalid template call or nesting exceeds 16")
	}
	if name == "content" {
		if !root || inc.used || arg != "." {
			return errors.New("jettmpl: content must appear once in the layout")
		}
		inc.used = true
		return c.fragment(inc.content, false)
	}
	if inc.files == nil || !strings.HasPrefix(name, "partials/") || !fs.ValidPath(name) || strings.ContainsAny(name, `\:"`) {
		return errors.New("jettmpl: expected partials/name")
	}
	for _, ancestor := range inc.path {
		if ancestor == name {
			return fmt.Errorf("jettmpl: recursive partial %s", name)
		}
	}
	src, found := inc.cache[name]
	if !found {
		var err error
		src, err = jetmarkup.ReadSource(inc.files, name+".html")
		if err != nil {
			return err
		}
		inc.cache[name] = src
	}
	if arg != "." {
		outer, err := c.enter("template", arg, nil)
		if err != nil {
			return err
		}
		defer c.leave(outer)
	}
	inc.path = append(inc.path, name)
	err := c.fragment(src, false)
	inc.path = inc.path[:len(inc.path)-1]
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (c *compiler) fragment(src string, root bool) error {
	if len(src) > c.budget || !utf8.ValidString(src) || strings.IndexByte(src, 0) >= 0 {
		return errors.New("jettmpl: invalid source encoding or expanded source exceeds 64 KiB")
	}
	c.budget -= len(src)
	var stack []string
	var frames []frame
	for len(src) > 0 {
		inTitle := len(stack) > 0 && stack[len(stack)-1] == "title"
		switch {
		case strings.HasPrefix(src, "{{"):
			key, rest, ok := strings.Cut(src[2:], "}}")
			if !ok {
				return errors.New("jettmpl: incomplete action")
			}
			src = rest
			op, arg, _ := strings.Cut(key, " ")
			switch {
			case !inTitle && (op == "if" || op == "range"):
				f, err := c.enter(op, arg, stack)
				if err != nil {
					return err
				}
				frames = append(frames, f)
				stack = nil
			case key == "end" || key == "else":
				if len(stack) != 0 || len(frames) == 0 {
					return errors.New("jettmpl: unexpected or unbalanced " + key)
				}
				f := frames[len(frames)-1]
				if key == "else" {
					if c.h != &f.branch.body {
						return errors.New("jettmpl: duplicate else")
					}
					c.finish()
					c.h, c.scope = &f.branch.otherwise, f.scope
				} else {
					c.leave(f)
					stack = f.tags
					frames = frames[:len(frames)-1]
				}
			case !inTitle && op == "template":
				if err := c.include(key, root && len(frames) == 0); err != nil {
					return err
				}
			default:
				if err := c.field(key, false); err != nil {
					return err
				}
			}
		case src[0] == '<':
			tag, rest, ok := strings.Cut(src[1:], ">")
			if !ok || (inTitle && tag != "/title") {
				return errors.New("jettmpl: invalid tag")
			}
			src = rest
			if name, closing := strings.CutPrefix(tag, "/"); closing {
				if len(stack) == 0 || stack[len(stack)-1] != name {
					return fmt.Errorf("jettmpl: unexpected closing tag %s", name)
				}
				stack = stack[:len(stack)-1]
				c.literal.WriteString("</" + name + ">")
			} else if root && len(frames) == 0 && tag == "!doctype html" && len(stack) == 0 {
				c.literal.WriteString("<!doctype html>")
			} else {
				name, err := c.open(tag)
				if err != nil {
					return err
				}
				if name != "br" {
					stack = append(stack, name)
				}
			}
		default:
			n := strings.IndexAny(src, "<{}")
			if n == 0 {
				return errors.New("jettmpl: unexpected brace")
			}
			if n < 0 {
				n = len(src)
			}
			c.literal.WriteString(src[:n])
			src = src[n:]
		}
	}
	if len(frames) > 0 {
		return errors.New("jettmpl: missing end")
	}
	if len(stack) > 0 {
		return fmt.Errorf("jettmpl: unclosed %s", stack[len(stack)-1])
	}
	return nil
}

var attribute = regexp.MustCompile(`^ +([a-z-]+)="([^"<>]*)"`)
var fixedStyle = regexp.MustCompile(`^[a-zA-Z0-9 :;,#.%_-]+$`)

func (c *compiler) open(tag string) (string, error) {
	name, _, _ := strings.Cut(tag, " ")
	switch name {
	case "html", "head", "title", "body", "a", "b", "i", "br", "nav":
	default:
		if !jetmarkup.TextElement(name) {
			return "", fmt.Errorf("jettmpl: unsupported tag %q", name)
		}
	}
	c.literal.WriteString("<" + name)
	seen := map[string]bool{}
	for rest := tag[len(name):]; rest != ""; {
		m := attribute.FindStringSubmatch(rest)
		if m == nil || seen[m[1]] {
			return "", errors.New("jettmpl: duplicate or malformed attribute")
		}
		rest = rest[len(m[0]):]
		attr, v := m[1], m[2]
		seen[attr] = true
		dynamic := strings.HasPrefix(v, "{{") && strings.HasSuffix(v, "}}")
		if !dynamic && strings.ContainsAny(v, "{}") {
			return "", errors.New("jettmpl: expected a whole attribute value")
		}
		switch attr {
		case "title", "aria-label", "lang", "class":
		case "href":
			if name != "a" || !dynamic && (!allowedLink(v) || strings.Contains(v, "&")) {
				return "", errors.New("jettmpl: invalid anchor link")
			}
		case "style":
			if dynamic || !fixedStyle.MatchString(v) {
				return "", errors.New("jettmpl: expected a fixed style")
			}
		default:
			return "", fmt.Errorf("jettmpl: unsupported attribute %s", attr)
		}
		c.literal.WriteString(" " + attr + `="`)
		if dynamic {
			if err := c.field(v[2:len(v)-2], attr == "href"); err != nil {
				return "", err
			}
		} else {
			c.literal.WriteString(v)
		}
		c.literal.WriteByte('"')
	}
	c.literal.WriteByte('>')
	return name, nil
}
