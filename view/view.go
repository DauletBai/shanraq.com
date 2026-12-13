// Package view compiles HTML pages with shared layouts and partials.
package view

import (
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"shanraq.com"
)

// Set is immutable after parsing and can serve concurrent requests.
type Set struct{ pages map[string]*template.Template }

// Parse reads layouts/<layout>.html, partials/**/*.html and pages/**/*.html.
// A page's body becomes "content". Page-local definitions override layout blocks.
func Parse(files fs.FS, layout string, funcs template.FuncMap) (*Set, error) {
	base := template.New("root").Option("missingkey=error").Funcs(funcs)
	parse := func(t *template.Template, name, path string) error {
		body, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		_, err = t.New(name).Parse(string(body))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return nil
	}
	if err := parse(base, "layout", "layouts/"+layout+".html"); err != nil {
		return nil, err
	}
	walk := func(dir string, fn func(string, string) error) error {
		return fs.WalkDir(files, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".html") {
				return nil
			}
			return fn(strings.TrimSuffix(path, ".html"), path)
		})
	}
	if _, err := fs.Stat(files, "partials"); err == nil {
		if err := walk("partials", func(name, path string) error { return parse(base, name, path) }); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	set := &Set{pages: make(map[string]*template.Template)}
	err := walk("pages", func(name, path string) error {
		page, err := base.Clone()
		if err != nil {
			return err
		}
		page.Option("missingkey=error")
		if err = parse(page, "content", path); err != nil {
			return err
		}
		set.pages[strings.TrimPrefix(name, "pages/")] = page
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(set.pages) == 0 {
		return nil, fmt.Errorf("view: no HTML pages in pages/")
	}
	return set, nil
}

// Handler binds a page name at route registration time. An unknown page is a
// programming error and panics before serving any requests.
func Handler[T any](set *Set, name string, load func(*http.Request) (T, error)) http.HandlerFunc {
	page := set.pages[name]
	if page == nil {
		panic("view: unknown page " + name)
	}
	return shanraq.HTML(page, "layout", load)
}

// PublicPages registers simple GET pages from pages/public/. Other templates
// remain private unless registered explicitly with Handler.
func (s *Set) PublicPages(mux shanraq.Registrar) error {
	for name := range s.pages {
		slug, ok := strings.CutPrefix(name, "public/")
		if !ok {
			continue
		}
		if !ValidSlug(slug) {
			return fmt.Errorf("view: invalid public page %q", name)
		}
		mux.Handle("GET /"+slug, Handler(s, name, func(*http.Request) (struct{}, error) { return struct{}{}, nil }))
	}
	return nil
}

var publicSlug = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// ValidSlug reports whether a name is available for a public page.
func ValidSlug(slug string) bool {
	return len(slug) <= 100 && publicSlug.MatchString(slug) && slug != "healthz" && slug != "readyz" && slug != "api" && slug != "static"
}
