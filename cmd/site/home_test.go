package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/api"
)

func TestHomeNavigation(t *testing.T) {
	for name, production := range map[string]bool{"development": false, "production": true} {
		t.Run(name, func(t *testing.T) {
			mux := new(shanraq.Mux)
			h := siteHandler(t.Context(), mux, api.New(mux, "Tea API", "v1"), production)
			pages := make(map[string]string)
			get := func(path string) string {
				t.Helper()
				if body, ok := pages[path]; ok {
					return body
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				if w.Code != 200 {
					t.Errorf("homepage links to %s which returned %d", path, w.Code)
				}
				pages[path] = w.Body.String()
				return pages[path]
			}

			home := get("/")
			_, content, _ := strings.Cut(home, "<main")
			main, _, _ := strings.Cut(content, "</main>")
			for _, section := range regexp.MustCompile(`<section id="([^"]+)"`).FindAllStringSubmatch(get("/docs"), -1) {
				if !strings.Contains(main, `href="/docs#`+section[1]+`"`) {
					t.Errorf("overview missing documentation topic %q", section[1])
				}
			}
			for _, link := range regexp.MustCompile(`href="(/[^"]*)"`).FindAllStringSubmatch(home, -1) {
				path, id, fragment := strings.Cut(link[1], "#")
				if body := get(path); fragment && !strings.Contains(body, `id="`+id+`"`) {
					t.Errorf("missing target for %s", link[1])
				}
			}
			for _, path := range []string{"/api/docs", "/examples/realtime"} {
				if strings.Contains(main, `href="`+path+`"`) == production {
					t.Errorf("unexpected visibility of %s", path)
				}
			}
			_, footer, _ := strings.Cut(home, "<footer")
			nav, signature, _ := strings.Cut(footer, "</nav>")
			icons := make(map[string]bool)
			for _, link := range strings.Split(nav, "<a ")[1:] {
				body, _, _ := strings.Cut(link, "</a>")
				_, svg, found := strings.Cut(body, `<svg aria-hidden="true"`)
				drawing, label, closed := strings.Cut(svg, "</svg>")
				if !found || !closed || icons[drawing] || strings.TrimSpace(label) == "" {
					t.Errorf("expected a distinct decorative icon and footer label in %s", body)
				}
				icons[drawing] = true
			}
			first, _, _ := strings.Cut(nav, "</div>")
			if !strings.Contains(first, `href="/docs"`) || !strings.Contains(first, `href="https://github.com/DauletBai/shanraq.com"`) ||
				!strings.Contains(signature, "Shanraq.com — Web Framework") {
				t.Error("expected documentation and GitHub together above the footer signature")
			}
		})
	}
}
