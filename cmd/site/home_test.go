package main

import (
	"image/jpeg"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/api"
)

func TestStudioPreviewThemes(t *testing.T) {
	mux := new(shanraq.Mux)
	h := siteHandler(t.Context(), mux, api.New(mux, "Tea API", "v1"), true)
	figure := regexp.MustCompile(`(?s)<figure class="studio-preview">(.*?)</figure>`)
	link := regexp.MustCompile(`<a class="preview-(light|dark)" href="([^"]+)"><img src="([^"]+)"`)
	for _, path := range []string{"/studio", "/studio/desktop", "/studio/admin"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		previews := figure.FindAllStringSubmatch(w.Body.String(), -1)
		if len(previews) == 0 {
			t.Errorf("no previews on %s", path)
		}
		for _, preview := range previews {
			pair := make(map[string]string)
			for _, match := range link.FindAllStringSubmatch(preview[1], -1) {
				theme, href, src := match[1], match[2], match[3]
				if href != src || pair[theme] != "" {
					t.Errorf("%s: expected one matching %s image and zoom link for %s", path, theme, src)
				}
				pair[theme] = src
				img := httptest.NewRecorder()
				h.ServeHTTP(img, httptest.NewRequest("GET", src, nil))
				if _, err := jpeg.DecodeConfig(img.Body); err != nil {
					t.Errorf("%s: invalid preview %s: %v", path, src, err)
				}
			}
			if len(pair) != 2 || pair["dark"] != strings.TrimSuffix(pair["light"], ".jpg")+"-dark.jpg" {
				t.Errorf("%s: expected matching light and dark previews, got %v", path, pair)
			}
		}
	}
}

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
				if suffix, ok := destinations[path]; ok {
					if w.Code != 302 || w.Header().Get("Location") != "https://studio.shanraq.com/"+suffix {
						t.Errorf("wrong demo destination on %s", path)
					}
				} else if w.Code != 200 {
					t.Errorf("site links to %s which returned %d", path, w.Code)
				}
				pages[path] = w.Body.String()
				return pages[path]
			}

			home := get("/go")
			_, content, _ := strings.Cut(home, "<main")
			main, _, _ := strings.Cut(content, "</main>")
			for _, section := range regexp.MustCompile(`<section id="([^"]+)"`).FindAllStringSubmatch(get("/docs"), -1) {
				if !strings.Contains(main, `href="/docs#`+section[1]+`"`) {
					t.Errorf("overview missing documentation topic %q", section[1])
				}
			}
			studio := get("/studio")
			if !strings.Contains(studio, `href="/go/studio"`) {
				t.Error("Studio should link to the interactive demo")
			}
			for _, path := range []string{"/studio", "/studio/desktop"} {
				if !strings.Contains(get(path), `href="/go/ai"`) {
					t.Errorf("missing AI simulation on %s", path)
				}
			}
			for _, path := range []string{"/studio", "/studio/admin"} {
				if !strings.Contains(get(path), `href="/go/admin"`) {
					t.Errorf("missing interactive Admin demo on %s", path)
				}
			}
			if !strings.Contains(main, `href="/studio"`) || !strings.Contains(studio, `href="/studio" aria-current="page"`) {
				t.Error("expected a Studio overview link and active navigation item")
			}
			links := regexp.MustCompile(`(?:href|src)="([/#][^"]*)"`)
			for _, source := range []string{"/", "/go", "/rust", "/examples/settlement", "/studio", "/studio/desktop", "/studio/admin"} {
				html := get(source)
				header, _, _ := strings.Cut(html, "</header>")
				repo := "shanraq.com"
				if source == "/rust" || source == "/examples/settlement" {
					repo = "shanraq-rust"
				}
				if !strings.Contains(header, `href="https://github.com/DauletBai/`+repo+`"`) {
					t.Errorf("missing GitHub link in header on %s", source)
				}
				if strings.HasPrefix(source, "/studio/") {
					overview, _, _ := strings.Cut(studio, "</main>")
					if !strings.Contains(overview, `href="`+source+`"`) || !strings.Contains(html, `class="guide wrap product-guide"`) {
						t.Errorf("expected a guide linked from Studio at %s", source)
					}
				}
				for _, link := range links.FindAllStringSubmatch(html, -1) {
					path, id, fragment := strings.Cut(link[1], "#")
					if path == "" {
						path = source
					}
					if body := get(path); fragment && !strings.Contains(body, `id="`+id+`"`) {
						t.Errorf("missing target for %s on %s", link[1], source)
					}
				}
			}
			for _, path := range []string{"/api/docs", "/examples/realtime"} {
				if strings.Contains(main, `href="`+path+`"`) == production {
					t.Errorf("unexpected visibility of %s", path)
				}
			}
			beforeFooter, footer, _ := strings.Cut(home, "<footer")
			nav, signature, _ := strings.Cut(footer, "</nav>")
			_, community, _ := strings.Cut(beforeFooter, `<section class="community"`)
			if !strings.Contains(community, "Become a sponsor") || strings.Count(community, `loading="lazy"`) != 3 {
				t.Error("expected a sponsorship invitation and three lazy logos above the menu")
			}
			for _, file := range []string{"astana-hub.png", "gov-kz.svg", "openai.svg"} {
				path := "/static/community/" + file
				if !strings.Contains(community, `src="`+path+`"`) || get(path) == "" {
					t.Errorf("missing footer asset %s", path)
				}
			}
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
			if !strings.Contains(first, `href="/docs"`) || !strings.Contains(first, `href="/studio"`) ||
				strings.Contains(nav, "github.com") ||
				!strings.Contains(signature, "Shanraq.com — Go &amp; Rust") {
				t.Error("expected Documentation and Studio in the footer with GitHub only in the header")
			}
			for _, column := range strings.Split(nav, "<div>")[1:] {
				if count := strings.Count(column, "<a "); count != 5 {
					t.Errorf("footer column has %d links, want 5", count)
				}
			}
		})
	}
}

func TestStorePreview(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/store", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, part := range []string{
		`href="/store" aria-current="page"`, "Go от первой строки до интернет-магазина", "DMK Press",
		`href="/static/go-book-cover.jpg"`, `src="/static/go-book-cover.jpg"`, "978-5-93700-544-1",
		"/studio/waitlist", "/studio/admin", "/go/studio", "/docs#start", "admin-dashboard-dark.jpg",
	} {
		if !strings.Contains(w.Body.String(), part) {
			t.Error(part)
		}
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/static/go-book-cover.jpg", nil))
	cfg, err := jpeg.DecodeConfig(w.Body)
	if w.Code != 200 || err != nil || cfg.Width != 3000 || cfg.Height != 2068 {
		t.Fatalf("unexpected publisher spread: HTTP %d, %dx%d, %v", w.Code, cfg.Width, cfg.Height, err)
	}
}

func TestEcosystemWalkthrough(t *testing.T) {
	h := benchmarkSite(t.Context())
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	hub := get("/")
	guide := get("/llms.txt")
	for _, path := range []string{"/go", "/rust"} {
		if !strings.Contains(hub, `class="branch" href="`+path+`"`) ||
			!strings.Contains(guide, origin+path) || !publicPage(path) {
			t.Errorf("incomplete branch integration for %s", path)
		}
	}
	if strings.Contains(hub+get("/go"), "settlement.js") {
		t.Error("settlement controls should load only on the settlement page")
	}
	overview := get("/rust")
	const rustRepo = "https://github.com/DauletBai/shanraq-rust"
	if !strings.Contains(guide, rustRepo) || !strings.Contains(overview, rustRepo+"/blob/main/LICENSE") ||
		!strings.Contains(overview, `"codeRepository":"`+rustRepo+`"`) {
		t.Error("missing Rust source or license metadata")
	}
	for _, needle := range []string{"Inside the core", "ISO 20022 messaging", "pacs.009", "pacs.002", "Simplicity", "Performance", "Security", "Role-based access", "Signed audit trail", "Independent verification", "Development roadmap", "shanraq_core", "/examples#rust-examples"} {
		if !strings.Contains(overview, needle) {
			t.Errorf("missing %q on /rust", needle)
		}
	}
	for _, needle := range []string{"PAY-001", "settlement.js", "settlement.csv", "snapshot", "step-controls"} {
		if strings.Contains(overview, needle) {
			t.Errorf("unexpected %q on /rust", needle)
		}
	}
	if !strings.Contains(get("/examples"), `href="/examples/settlement"`) {
		t.Error("missing Rust example")
	}
	rust := get("/examples/settlement")
	states := regexp.MustCompile(`(?s)<article class="snapshot">(.*?)</article>`).FindAllString(rust, -1)
	if len(states) != 4 || !strings.Contains(rust, `class="step-controls" hidden`) || !strings.Contains(rust, "/static/settlement.js") {
		t.Fatal("expected a readable four-step walkthrough before JavaScript loads")
	}
	for i, event := range []string{"Opening", "Settled PAY-001 · KZT 250.00", "Replayed PAY-001 · KZT 250.00", "Rejected PAY-002 · KZT 900.00"} {
		a, b, entries := "750.00", "750.00", "1"
		if i == 0 {
			a, b, entries = "1000.00", "500.00", "0"
		}
		for _, value := range []string{event, "Bank A<strong>KZT " + a, "Bank B<strong>KZT " + b, "Total <b>KZT 1500.00", "Journal entries <b>" + entries} {
			if !strings.Contains(states[i], value) {
				t.Errorf("missing %q on step %d", value, i+1)
			}
		}
	}
}

func TestBrandMotion(t *testing.T) {
	h := benchmarkSite(t.Context())
	for _, path := range []string{"/assets/brand/shanraq.svg", "/assets/brand/shanraq-light.svg", "/assets/brand/readme-pulse.svg", "/assets/pulse-line.svg"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		svg := w.Body.String()
		if w.Code != 200 || !strings.Contains(svg, "prefers-reduced-motion") || !strings.Contains(svg, "infinite") {
			t.Errorf("%s must loop and support reduced motion", path)
		}
		if path == "/assets/brand/readme-pulse.svg" {
			css := strings.Join(strings.Fields(svg), " ")
			for _, key := range []string{"pulse-sweep 1.83s", "heartbeat 1.83s", "12% { transform: translateX(277px)", "42% { transform: translateX(776px)", "12% { transform: scale(1.08)", "42% { transform: scale(1.05)", `opacity="0.30"`} {
				if !strings.Contains(css, key) {
					t.Errorf("missing synchronized heartbeat %q", key)
				}
			}
		}
		if path == "/assets/pulse-line.svg" && (!strings.Contains(svg, `opacity="0.30"`) || !strings.Contains(svg, "translateX(1230px)")) {
			t.Error("expected a left-to-right pulse at 30% opacity")
		}
	}
}
