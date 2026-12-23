// Package view compiles HTML pages with shared layouts and partials.
package view

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	shnrq "shanraq.com"
	"shanraq.com/internal/jethttp/tcp"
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

var publicSlug = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// ValidSlug reports whether a name is available for a public page.
func ValidSlug(slug string) bool {
	return len(slug) <= 100 && publicSlug.MatchString(slug) && slug != "healthz" && slug != "readyz" && slug != "api" && slug != "static"
}

// Layout returns a compiled page. Treat the result as immutable.
func (s *Set) Layout(name string) *template.Template {
	if p := s.pages[name]; p != nil {
		return p.Lookup("layout")
	}
	panic("view: unknown page " + name)
}

// PublicSlugs lists only explicitly public pages in deterministic order.
func (s *Set) PublicSlugs() ([]string, error) {
	var slugs []string
	for name := range s.pages {
		slug, ok := strings.CutPrefix(name, "public/")
		if !ok {
			continue
		}
		if !ValidSlug(slug) {
			return nil, fmt.Errorf("view: invalid public page %q", name)
		}
		slugs = append(slugs, slug)
	}
	slices.Sort(slugs)
	return slugs, nil
}

// Handler binds a typed loader to a layout. Only trusted same-origin assets
// may be used on this origin. Loader errors never leak into the response.
func Handler[T any](set *Set, name string, load func(context.Context, shnrq.Input) (T, error)) shnrq.Action {
	layout := set.Layout(name)
	// Only remember a bounded size per route. Never share a writer, page
	// contents or loader data between requests.
	var size atomic.Uint32
	return func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		data, err := load(ctx, in)
		if err != nil {
			return shnrq.JSON(500, "page unavailable")
		}
		hint := size.Load()
		reply := tcp.WebPage(layout, data, int(hint))
		if reply.Status == 200 {
			next := uint32(min(len(reply.Body), 8192))
			if next != hint {
				size.Store(next)
			}
		}
		return reply
	}
}

// PreRender executes a trusted layout once at registration. Only use this for
// identical public content, never for personal data, nonces or expiring links.
// Each call returns its own body so middleware may not change another response.
func (s *Set) PreRender(name string, data any) (shnrq.Action, error) {
	page := s.pages[name]
	if page == nil {
		return nil, fmt.Errorf("view: unknown page %q", name)
	}
	reply := tcp.WebPage(page.Lookup("layout"), data, 0)
	if reply.Status != 200 || !utf8.Valid(reply.Body) {
		return nil, fmt.Errorf("view: cannot render page %q", name)
	}
	return func(context.Context, shnrq.Input) shnrq.Reply {
		r := reply
		r.Body = bytes.Clone(reply.Body)
		return r
	}, nil
}

// PublicPages compiles GET routes for pages/public/*.html only.
func (s *Set) PublicPages() ([]shnrq.Endpoint, error) {
	slugs, err := s.PublicSlugs()
	if err != nil {
		return nil, err
	}
	var routes []shnrq.Endpoint
	for _, slug := range slugs {
		routes = append(routes, shnrq.Endpoint{Method: "GET", Path: "/" + slug, Handle: Handler(s, "public/"+slug, func(context.Context, shnrq.Input) (struct{}, error) { return struct{}{}, nil })})
	}
	return routes, nil
}

// Static preloads trusted embedded CSS, JS, SVG, PNG, JPEG and WebP files
// under /static/. Use only build-time assets. Reply bodies are read-only.
func Static(files fs.FS) ([]shnrq.Endpoint, error) { return tcp.Static(files) }
