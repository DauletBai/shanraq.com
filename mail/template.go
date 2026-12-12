package mail

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
	text "text/template"
)

type translation struct {
	plain *text.Template
	html  *template.Template
}

// Templates holds one message in several languages. Parse once at startup.
type Templates[T any] struct {
	languages map[string]translation
	fallback  string
}

func normalize(lang string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(lang), "_", "-"))
}

// Parse reads matching LANG.txt and LANG.html files from the root.
// Each text template defines "subject" and uses its remaining text as the body.
func Parse[T any](files fs.FS, fallback string) (*Templates[T], error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	set := &Templates[T]{map[string]translation{}, normalize(fallback)}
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
			pair.html, err = template.New(name).Option("missingkey=error").Parse(string(src))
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
	var subject, body, html bytes.Buffer
	if err := pair.plain.ExecuteTemplate(&subject, "subject", data); err != nil {
		return Content{}, err
	}
	if err := pair.plain.Execute(&body, data); err != nil {
		return Content{}, err
	}
	if err := pair.html.Execute(&html, data); err != nil {
		return Content{}, err
	}
	c := Content{subject.String(), strings.TrimSpace(body.String()), strings.TrimSpace(html.String())}
	if err := c.Validate(); err != nil {
		return Content{}, err
	}
	return c, nil
}
