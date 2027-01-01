package main

import (
	"image/jpeg"
	"regexp"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestStudioPreviewThemes(t *testing.T) {
	mux := new(web.Routes)
	h := siteHandler(t.Context(), mux, true)
	figure := regexp.MustCompile(`(?s)<figure class="studio-preview">(.*?)</figure>`)
	link := regexp.MustCompile(`<a class="preview-(light|dark)" href="([^"]+)">\s*<img\s+src="([^"]+)"`)
	for _, path := range []string{"/studio", "/studio/desktop", "/studio/admin"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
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
				img := web.NewResponse("test")
				h(img, testRequest("GET", src, nil))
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
			mux := new(web.Routes)
			h := siteHandler(t.Context(), mux, production)
			pages := make(map[string]string)
			get := func(path string) string {
				t.Helper()
				if body, ok := pages[path]; ok {
					return body
				}
				w := web.NewResponse("test")
				h(w, testRequest("GET", path, nil))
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
			links := regexp.MustCompile(`(?:href|src|srcset)="([/#][^"]*)"`)
			for _, metadata := range publicPages {
				source := metadata.Path
				html := get(source)
				header, _, _ := strings.Cut(html, "</header>")
				_, primary, _ := strings.Cut(header, `id="nav">`)
				primary, _, _ = strings.Cut(primary, "</nav>")
				if strings.Count(primary, "<summary>") != 6 {
					t.Errorf("expected six branch menus on %s", source)
				}
				for _, item := range branchMenus {
					_, panel, found := strings.Cut(primary, "<summary>"+item.Label+"</summary>")
					panel, _, _ = strings.Cut(panel, "</details>")
					if !found || !strings.Contains(panel, `href="`+item.GoURL+`"`) || !strings.Contains(panel, `href="`+item.RustURL+`"`) || !strings.Contains(panel, `href="`+item.BloodURL+`"`) {
						t.Errorf("missing %s destinations on %s", item.Label, source)
					}
				}
				repo := "shanraq.com"
				if strings.HasPrefix(source, "/blood") || source == "/examples/loom" {
					repo = "shanraq-blood"
				} else if strings.HasPrefix(source, "/rust") || source == "/examples/settlement" {
					repo = "shanraq-rust"
					_, footer, _ := strings.Cut(html, `<nav aria-label="Footer">`)
					footer, _, _ = strings.Cut(footer, "</nav>")
					for _, item := range branchMenus {
						if !strings.Contains(footer, `href="`+item.RustURL+`"`) {
							t.Errorf("missing Rust footer link to %s on %s", item.RustURL, source)
						}
					}
				}
				if !strings.Contains(header, `href="https://github.com/DauletBai/`+repo+`"`) {
					t.Errorf("missing GitHub link in header on %s", source)
				}
				if source == "/studio/desktop" || source == "/studio/admin" {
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
				if strings.Contains(main, `href="`+path+`"`) {
					t.Errorf("unexpected visibility of %s", path)
				}
			}
			beforeFooter, footer, _ := strings.Cut(home, "<footer")
			nav, signature, _ := strings.Cut(footer, "</nav>")
			_, community, _ := strings.Cut(beforeFooter, `<section class="community"`)
			if !strings.Contains(community, "Become a sponsor") || strings.Count(community, `loading="lazy"`) != 3 {
				t.Error("expected a sponsorship invitation and three lazy logos above the menu")
			}
			for _, path := range []string{"/", "/go", "/rust", "/docs"} {
				_, section, _ := strings.Cut(get(path), `<section class="community"`)
				section, _, _ = strings.Cut(section, "</section>")
				_, banner, found := strings.Cut(section, `<a href="https://shanraq.org/">`)
				banner, _, _ = strings.Cut(banner, "</a>")
				if !found || !strings.Contains(banner, "Shanraq.org") || !strings.Contains(banner, "Information support") ||
					!strings.Contains(banner, "shanraq-org.svg") || strings.Contains(section, "openai.com") {
					t.Errorf("unexpected information support link on %s", path)
				}
			}
			for _, file := range []string{"astana-hub.png", "gov-kz.svg", "shanraq-org.svg"} {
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
				!strings.Contains(signature, "Shan'raq — Go, Rust &amp; Blood") {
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
	h := routes(t.Context(), new(web.Routes))
	w := web.NewResponse("test")
	h(w, testRequest("GET", "/store", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, part := range []string{
		`href="/store" aria-current="page"`, "Go: от первой строки до интернет-магазина", "DMK Press",
		`href="/static/go-book-cover.jpg"`, `src="/static/go-book-cover.jpg"`, "978-5-93700-544-1",
		`href="https://www.dmkpress.com/catalog/computer/programming/978-5-93700-544-1/"`, "Order at DMK Press", "Print or PDF",
		"/studio/waitlist", "/studio/admin", "/go/studio", "/docs#start", "desktop-builder-dark.jpg",
	} {
		if !strings.Contains(w.Body.String(), part) {
			t.Error(part)
		}
	}
	w = web.NewResponse("test")
	h(w, testRequest("GET", "/static/go-book-cover.jpg", nil))
	cfg, err := jpeg.DecodeConfig(w.Body)
	if w.Code != 200 || err != nil || cfg.Width != 3000 || cfg.Height != 2068 {
		t.Fatalf("unexpected publisher spread: HTTP %d, %dx%d, %v", w.Code, cfg.Width, cfg.Height, err)
	}
}

func TestEcosystemWalkthrough(t *testing.T) {
	h := benchmarkSite(t.Context())
	get := func(path string) string {
		t.Helper()
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	hub := get("/")
	guide := get("/llms.txt")
	for _, path := range []string{"/go", "/rust", "/blood"} {
		if !strings.Contains(hub, `class="branch" href="`+path+`"`) ||
			!strings.Contains(guide, origin+path) || !publicPage(path) {
			t.Errorf("incomplete branch integration for %s", path)
		}
	}
	if strings.Contains(hub+get("/go"), "settlement.js") {
		t.Error("settlement controls should load only on the settlement page")
	}
	for _, path := range []string{"/rust/docs", "/rust/cli"} {
		page := get(path)
		if strings.Count(page, `id="engine"`) != 1 || !strings.Contains(page, `href="#engine"`) {
			t.Errorf("missing payment engine section or navigation on %s", path)
		}
		if strings.Count(page, `id="snapshots"`) != 1 || !strings.Contains(page, `href="#snapshots"`) {
			t.Errorf("missing snapshot section or navigation on %s", path)
		}
	}
	overview := get("/rust")
	const rustRepo = "https://github.com/DauletBai/shanraq-rust"
	if !strings.Contains(guide, rustRepo) || !strings.Contains(overview, rustRepo+"/blob/main/LICENSE") ||
		!strings.Contains(overview, `"codeRepository":"`+rustRepo+`"`) {
		t.Error("missing Rust source or license metadata")
	}
	for _, needle := range []string{"Inside the core", "Replicated settlement", "Parallel replication", "Pipelined consensus", "Adaptive batching", "/rust/docs#engine", "/rust/docs#snapshots", "/rust/cli#snapshots", "/rust/docs#io", "/rust/cli#io", "/rust/docs#pipeline", "/rust/cli#pipeline", "/examples/settlement#reservation", "/examples/settlement#rtgs", "/examples/settlement#recovery", "ISO 20022 messaging", "pacs.009", "pacs.002", "Simplicity", "Performance", "Security", "Role-based access", "Signed audit trail", "Independent verification", "Development roadmap", "shanraq_core", "/rust/benchmarks"} {
		if !strings.Contains(overview, needle) {
			t.Errorf("missing %q on /rust", needle)
		}
	}
	for _, needle := range []string{"PAY-001", "settlement.js", "settlement.csv", `class="snapshot"`, "step-controls"} {
		if strings.Contains(overview, needle) {
			t.Errorf("unexpected %q on /rust", needle)
		}
	}
	if !strings.Contains(get("/examples"), `href="/examples/settlement"`) {
		t.Error("missing Rust example")
	}
	rust := get("/examples/settlement")
	if !strings.Contains(rust, `id="reservation"`) || !strings.Contains(rust, `download href="/static/lifecycle.csv"`) ||
		strings.Count(rust, `name="decision"`) != 3 || strings.Count(rust, `aria-controls="result-0" checked`) != 1 {
		t.Fatal("missing payment hold controls or recording")
	}
	expected := []paymentDecision{
		{"Reserved", "KZT 1000.00", "KZT 250.00", "KZT 750.00", "KZT 500.00", "0"},
		{"Settled", "KZT 750.00", "KZT 0.00", "KZT 750.00", "KZT 750.00", "1"},
		{"Cancelled", "KZT 1000.00", "KZT 0.00", "KZT 1000.00", "KZT 500.00", "0"},
	}
	for i, decision := range paymentDecisions() {
		if decision != expected[i] {
			t.Errorf("unexpected decision %d: %+v", i, decision)
		}
	}
	panels := strings.Split(rust, `class="decision"`)[1:]
	if len(panels) != len(expected) {
		t.Fatal("missing recorded decision")
	}
	adjacentTerms := regexp.MustCompile(`</dt>\s*<dd>`)
	for i, d := range expected {
		panel, _, _ := strings.Cut(panels[i], "</p>")
		panel = adjacentTerms.ReplaceAllString(panel, "</dt><dd>")
		if !strings.Contains(panel, "Available</dt><dd>"+d.AvailableA+"</dd>") ||
			!strings.Contains(panel, "B · Booked</dt><dd>"+d.BookedB+"</dd>") ||
			!strings.Contains(panel, "Journal entries <b>"+d.Postings+"</b>") {
			t.Errorf("missing outcome for %s", d.Status)
		}
	}
	immediate, business, ok := strings.Cut(rust, `id="rtgs"`)
	if !ok || !strings.Contains(business, `download href="/static/rtgs.csv"`) ||
		strings.Count(rust, `class="step-controls" hidden`) != 3 {
		t.Fatal("missing RTGS walkthrough")
	}
	snapshots := regexp.MustCompile(`(?s)<article\s+class="snapshot"\s+data-next="[^"]+"\s*>(.*?)</article>`)
	business, recovery, ok := strings.Cut(business, `id="recovery"`)
	if !ok || !strings.Contains(recovery, `download href="/static/recovery.csv"`) {
		t.Fatal("missing recovery drill")
	}
	drill := snapshots.FindAllString(recovery, -1)
	if len(drill) != 5 {
		t.Fatal("expected five recovery states without JavaScript")
	}
	for i, step := range drill {
		a, b, held, posted := "1000", "500", "1", "0"
		if i >= 2 {
			a, b, held, posted = "300", "1200", "0", "1"
		}
		commands := []string{"2", "2", "3", "3", "4"}[i]
		for _, want := range []string{"Bank A<strong>USD " + a + ".00", "Bank B<strong>USD " + b + ".00", "Held <b>" + held, "Queued <b>" + held, "Settled <b>" + posted, "Commands <b>" + commands} {
			if !strings.Contains(step, want) {
				t.Errorf("missing %q in recovery step %d", want, i+1)
			}
		}
	}
	day := snapshots.FindAllString(business, -1)
	if len(day) != 6 {
		t.Fatal("expected six business day states without JavaScript")
	}
	for i, row := range [][6]string{
		{"100", "500", "400", "0", "0", "0"}, {"100", "500", "400", "2", "0", "0"},
		{"150", "500", "350", "1", "2", "0"}, {"0", "650", "350", "0", "4", "0"},
		{"0", "650", "350", "1", "4", "0"}, {"0", "650", "350", "0", "4", "1"},
	} {
		for _, want := range []string{"Bank A<strong>USD " + row[0] + ".00", "Bank B<strong>USD " + row[1] + ".00", "Bank C<strong>USD " + row[2] + ".00", "Queued <b>" + row[3], "Settled <b>" + row[4], "Expired <b>" + row[5]} {
			if !strings.Contains(day[i], want) {
				t.Errorf("missing %q in day step %d", want, i+1)
			}
		}
	}
	states := snapshots.FindAllString(immediate, -1)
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
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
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

func TestDistinctBranchDestinations(t *testing.T) {
	site := benchmarkSite(t.Context())
	seen := make(map[string]bool)
	for _, menu := range branchMenus {
		for _, path := range []string{menu.GoURL, menu.RustURL, menu.BloodURL} {
			if seen[path] || path == "/rust" || path == "/go" || path == "/blood" || strings.ContainsAny(path, "#?") {
				t.Fatalf("expected an independent page for %s, got %s", menu.Label, path)
			}
			seen[path] = true
			w := web.NewResponse("test")
			site(w, testRequest("GET", path, nil))
			body := w.Body.String()
			_, nav, _ := strings.Cut(body, `id="nav">`)
			nav, _, _ = strings.Cut(nav, "</nav>")
			if w.Code != 200 || strings.Count(nav, "aria-current=") != 1 || !strings.Contains(nav, `href="`+path+`" aria-current="page"`) {
				t.Errorf("wrong active destination on %s", path)
			}
			if strings.Contains(body, `href="/rust#benchmarks`) || strings.Contains(body, `href="/rust#group-commit`) {
				t.Errorf("stale financial link on %s", path)
			}
		}
	}
}

func TestStudioProductBoundaries(t *testing.T) {
	h := siteHandler(t.Context(), new(web.Routes), true)
	for _, tc := range []struct {
		path, start, end, image, destination string
	}{
		{"/studio", `id="studio"`, "</section>", "studio-sandbox", "/go/studio"},
		{"/studio", `id="desktop"`, "</section>", "desktop-builder", "/studio/desktop"},
		{"/studio", `id="admin"`, "</section>", "admin-dashboard", "/go/admin"},
		{"/store", `id="software"`, "</section>", "desktop-builder", "/studio/waitlist"},
	} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", tc.path, nil))
		_, rest, ok := strings.Cut(w.Body.String(), tc.start)
		part, _, closed := strings.Cut(rest, tc.end)
		if w.Code != 200 || !ok || !closed || !strings.Contains(part, `href="`+tc.destination+`"`) {
			t.Errorf("%s %s: expected link to %s", tc.path, tc.start, tc.destination)
		}
		for _, suffix := range []string{".jpg", "-dark.jpg"} {
			if !strings.Contains(part, `src="/static/studio/`+tc.image+suffix+`"`) {
				t.Errorf("%s %s: expected preview %s%s", tc.path, tc.start, tc.image, suffix)
			}
		}
	}
}
