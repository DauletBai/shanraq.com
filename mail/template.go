package mail

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
	"sync"
	text "text/template"

	"shanraq.com/jettmpl"
)

type renderHTML[T any] func(*bytes.Buffer, T) ([]byte, error)

// All three parts use one private workspace. Copy each result to an owned
// string before resetting. Clear even the unused tail before another render.
var workspaces = sync.Pool{New: func() any {
	b := new(bytes.Buffer)
	b.Grow(512)
	return b
}}

func releaseWorkspace(b *bytes.Buffer) {
	if b.Cap() > 4096 {
		return
	}
	b.Reset()
	clear(b.AvailableBuffer()[:b.Cap()])
	workspaces.Put(b)
}

type translation[T any] struct {
	plain *text.Template
	html  renderHTML[T]
}

// Templates holds one message in several languages. Parse once at startup.
type Templates[T any] struct {
	languages map[string]translation[T]
	fallback  string
}

func normalize(lang string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(lang), "_", "-"))
}

// Parse reads matching LANG.txt and LANG.html files from the root.
// HTML messages use html/template for contextual escaping in links,
// attributes and text. Only load templates from a trusted source.
// Each text template defines "subject" and uses its remaining text as the body.
func Parse[T any](files fs.FS, fallback string) (*Templates[T], error) {
	return parse[T](files, fallback, func(name, source string) (renderHTML[T], error) {
		page, err := template.New(name).Option("missingkey=error").Parse(source)
		if err != nil {
			return nil, err
		}
		return func(b *bytes.Buffer, data T) ([]byte, error) {
			if err := page.Execute(b, data); err != nil {
				return nil, err
			}
			return b.Bytes(), nil
		}, nil
	})
}

// ParseNative compiles every localized HTML body with jettmpl. Unsupported
// markup fails at startup. Subject and plain text retain the Parse grammar.
func ParseNative[T any](files fs.FS, fallback string) (*Templates[T], error) {
	return parse[T](files, fallback, func(name, source string) (renderHTML[T], error) {
		page, err := jettmpl.CompileHTML[T](source)
		if err != nil {
			return nil, fmt.Errorf("mail: %s: %w", name, err)
		}
		return func(b *bytes.Buffer, data T) ([]byte, error) {
			return page.RenderInto(b.AvailableBuffer(), data)
		}, nil
	})
}

func parse[T any](files fs.FS, fallback string, compile func(string, string) (renderHTML[T], error)) (*Templates[T], error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	set := &Templates[T]{map[string]translation[T]{}, normalize(fallback)}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		stem, ext, ok := strings.Cut(name, ".")
		if !ok || ext != "txt" && ext != "html" {
			continue
		}
		lang := normalize(stem)
		if lang == "" {
			return nil, fmt.Errorf("mail: invalid locale in %s", name)
		}
		src, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		pair := set.languages[lang]
		if ext == "txt" {
			if pair.plain != nil {
				return nil, fmt.Errorf("mail: duplicate locale %s", lang)
			}
			pair.plain, err = text.New(name).Option("missingkey=error").Parse(string(src))
		} else {
			if pair.html != nil {
				return nil, fmt.Errorf("mail: duplicate locale %s", lang)
			}
			pair.html, err = compile(name, string(src))
		}
		if err != nil {
			return nil, err
		}
		set.languages[lang] = pair
	}
	if _, ok := set.languages[set.fallback]; !ok {
		return nil, fmt.Errorf("mail: missing fallback locale %q", fallback)
	}
	for lang, pair := range set.languages {
		if pair.plain == nil || pair.plain.Lookup("subject") == nil || pair.html == nil {
			return nil, fmt.Errorf("mail: %s needs a subject, text and HTML", lang)
		}
	}
	return set, nil
}

// Render tries the requested locale, its base language and then the fallback.
func (t *Templates[T]) Render(locale string, data T) (Content, error) {
	lang := normalize(locale)
	pair, ok := t.languages[lang]
	if !ok {
		base, _, _ := strings.Cut(lang, "-")
		if pair, ok = t.languages[base]; !ok {
			pair = t.languages[t.fallback]
		}
	}
	b := workspaces.Get().(*bytes.Buffer)
	defer releaseWorkspace(b)
	value := any(data)
	if err := pair.plain.ExecuteTemplate(b, "subject", value); err != nil {
		return Content{}, err
	}
	c := Content{Subject: b.String()}
	b.Reset()
	if err := pair.plain.Execute(b, value); err != nil {
		return Content{}, err
	}
	c.Text = strings.TrimSpace(b.String())
	b.Reset()
	html, err := pair.html(b, data)
	if err != nil {
		return Content{}, err
	}
	c.HTML = strings.TrimSpace(string(html))
	if err := c.Validate(); err != nil {
		return Content{}, err
	}
	return c, nil
}
