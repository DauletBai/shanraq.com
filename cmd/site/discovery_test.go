package main

import (
	"encoding/json"
	"encoding/xml"
	"html"
	"image/png"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestJetLogoOnlyInGuide(t *testing.T) {
	h := benchmarkSite(t.Context())
	for path, want := range map[string]int{"/": 0, "/go": 0, "/benchmarks": 0, "/docs": 1} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 200 || strings.Count(w.Body.String(), "/assets/brand/jethttp/jethttp.png") != want {
			t.Errorf("%s: expected %d JetHTTP illustrations", path, want)
		}
	}
}

func TestSiteAssetRevalidation(t *testing.T) {
	h := benchmarkSite(t.Context())
	for _, path := range []string{"/assets/pulse-line.svg", "/static/settlement.csv", "/static/lifecycle.csv", "/static/rtgs.csv", "/static/recovery.csv", "/static/settlement.js", "/static/ecosystem.css", "/static/site.css", "/assets/theme.js", "/static/benchmarks.css", "/static/go-book-cover.jpg", "/assets/brand/shanraq.svg", "/assets/brand/jethttp/jethttp.png"} {
		first := web.NewResponse("test")
		h(first, testRequest("GET", path, nil))
		tag := first.Header().Get("ETag")
		if first.Code != 200 || first.Body.Len() == 0 || tag == "" {
			t.Fatalf("%s missing asset or validator", path)
		}
		req := testRequest("GET", path, nil)
		req.Header.Set("If-None-Match", tag)
		again := web.NewResponse("test")
		h(again, req)
		if again.Code != 304 || again.Body.Len() != 0 || again.Header().Get("ETag") != tag {
			t.Fatalf("%s failed revalidation with status %d", path, again.Code)
		}
		t.Logf("%s %d bytes, revalidated with no body", path, first.Body.Len())
	}
	if _, err := publicFiles.Open("templates/layout.html"); err == nil {
		t.Fatal("public filesystem contains templates")
	}
}

func TestPublicPageViewCoverage(t *testing.T) {
	script, err := publicFiles.ReadFile("static/audience.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range publicPages {
		if !publicPage(page.Path) || !strings.Contains(string(script), "'"+page.Path+"'") {
			t.Errorf("missing page in browser or server view allowlist: %s", page.Path)
		}
	}
}

func TestProductionDiscovery(t *testing.T) {
	mux := new(web.Routes)
	h := siteHandler(t.Context(), mux, true)
	get := func(path string) *web.Response {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		return w
	}
	robots := get("/robots.txt")
	for _, file := range []string{"/static/shanraq-card.png", "/static/ecosystem-card.png"} {
		card := get(file)
		cfg, err := png.DecodeConfig(card.Body)
		if err != nil || cfg.Width != 1200 || cfg.Height != 630 || card.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("invalid social card: %v %v", cfg, err)
		}
	}
	guide := get("/llms.txt")
	if guide.Code != 200 || !strings.HasPrefix(guide.Header().Get("Content-Type"), "text/plain") || !strings.Contains(guide.Body.String(), origin+"/docs") {
		t.Fatal("missing plain text guide")
	}
	if get("/docs?go-get=1").Header().Get("X-Robots-Tag") != "noindex" || !strings.Contains(get("/privacy").Body.String(), `name="robots" content="noindex"`) {
		t.Fatal("indexable utility page")
	}
	if robots.Code != 200 || !strings.Contains(robots.Body.String(), "Sitemap: https://shanraq.com/sitemap.xml") {
		t.Fatalf("bad robots response: %d %s", robots.Code, robots.Body)
	}
	sitemap := get("/sitemap.xml")
	if sitemap.Code != 200 || !strings.HasPrefix(sitemap.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("bad sitemap response: %d %v", sitemap.Code, sitemap.Header())
	}
	var parsed struct {
		XMLName   xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		Locations []string `xml:"url>loc"`
	}
	if err := xml.Unmarshal(sitemap.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{waitPath: true, "/": true, "/go": true, "/blood": true, "/blood/docs": true, "/examples/loom": true, "/blood/cli": true, "/blood/benchmarks": true, "/blood/studio": true, "/blood/store": true, "/rust": true, "/rust/docs": true, "/rust/benchmarks": true, "/rust/studio": true, "/rust/store": true, "/rust/cli": true, "/examples/settlement": true, "/docs": true, "/jethttp": true, "/examples": true, "/cli": true, "/benchmarks": true, "/store": true, "/studio": true, "/studio/desktop": true, "/studio/admin": true, "/examples/catalog": true}
	seen := map[string]string{}
	for _, loc := range parsed.Locations {
		u, err := url.Parse(loc)
		if err != nil || u.Scheme != "https" || u.Host != "shanraq.com" || u.Fragment != "" || u.RawQuery != "" || !want[u.Path] {
			t.Fatalf("unexpected sitemap entry: %s", loc)
		}
		delete(want, u.Path)
		body := get(u.Path + "?utm_source=test").Body.String()
		m := regexp.MustCompile(`<script type="application/ld\+json">([^<]+)</script>`).FindStringSubmatch(body)
		var schema struct {
			Context                            string `json:"@context"`
			URL, Name, InLanguage, Description string
			MainEntity                         struct{ ProgrammingLanguage, CodeRepository, License string }
		}
		if len(m) != 2 || json.Unmarshal([]byte(m[1]), &schema) != nil || schema.Context != "https://schema.org" || schema.URL != loc || schema.InLanguage != "en" || !strings.Contains(body, "<title>"+html.EscapeString(schema.Name)+"</title>") || (u.Path == "/go" && schema.MainEntity.ProgrammingLanguage != "Go") {
			t.Errorf("invalid JSON-LD on %s", loc)
		}
		description := html.EscapeString(schema.Description)
		if description == "" || !strings.Contains(body, `name="description" content="`+description+`"`) || !strings.Contains(body, `property="og:description" content="`+description+`"`) {
			t.Errorf("inconsistent page, Open Graph and JSON-LD descriptions on %s", loc)
		}
		if u.Path == "/rust" && schema.MainEntity.ProgrammingLanguage != "Rust" {
			t.Errorf("invalid Rust metadata on %s", loc)
		}
		const bloodRepo = "https://github.com/DauletBai/shanraq-blood"
		if u.Path == "/blood" && (schema.MainEntity.ProgrammingLanguage != "Blood" ||
			schema.MainEntity.CodeRepository != bloodRepo || schema.MainEntity.License != bloodRepo+"/blob/main/LICENSE") {
			t.Errorf("invalid Blood source metadata on %s", loc)
		}
		if strings.HasPrefix(u.Path, "/blood") || u.Path == "/examples/loom" {
			if !strings.Contains(body, `href="`+bloodRepo+`"`) || !strings.Contains(schema.Name, "Blood") {
				t.Errorf("missing Blood project link or page title on %s", loc)
			}
		}
		cardPath := "/static/shanraq-card.png"
		if u.Path == "/" || strings.HasPrefix(u.Path, "/rust") || u.Path == "/examples/settlement" || strings.HasPrefix(u.Path, "/blood") || u.Path == "/examples/loom" {
			cardPath = "/static/ecosystem-card.png"
		}
		if !strings.Contains(body, `property="og:image" content="https://shanraq.com`+cardPath+`"`) || !strings.Contains(body, `name="twitter:card" content="summary_large_image"`) {
			t.Errorf("missing social card on %s", loc)
		}
		if strings.Count(body, `rel="canonical"`) != 1 || !strings.Contains(body, `rel="canonical" href="`+loc+`"`) || !strings.Contains(body, `property="og:url" content="`+loc+`"`) {
			t.Errorf("invalid canonical URL on %s", loc)
		}
		for _, pattern := range []string{`<title>([^<]+)</title>`, `name="description" content="([^"]+)"`} {
			m := regexp.MustCompile(pattern).FindStringSubmatch(body)
			if len(m) != 2 {
				t.Errorf("missing metadata on %s", loc)
			} else if other := seen[m[1]]; other != "" {
				t.Errorf("duplicate metadata on %s and %s", other, loc)
			} else {
				seen[m[1]] = loc
			}
		}
		if p := get(u.Path); strings.Contains(strings.ToLower(p.Header().Get("X-Robots-Tag")), "noindex") ||
			strings.Contains(p.Body.String(), `name="robots" content="noindex`) {
			t.Errorf("sitemap entry marked noindex: %s", loc)
		} else if p.Code != 200 || !strings.HasPrefix(p.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("unavailable sitemap entry %s: %d", loc, p.Code)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing entries: %v", want)
	}
}

func TestBenchmarkDiscovery(t *testing.T) {
	h := benchmarkSite(t.Context())
	for _, method := range []string{"GET", "HEAD"} {
		for _, query := range []string{
			"sample=basic", "sample=current&run=all", "sample=current&run=best",
			"workers=128&metric=p99_us&mode=warm&route=/items/42&sample=dec16",
		} {
			w := web.NewResponse("test")
			h(w, testRequest(method, "/benchmarks?"+query, nil))
			if w.Code != 301 || w.Header().Get("Location") != "/benchmarks" {
				t.Errorf("%s %s: %d %q", method, query, w.Code, w.Header().Get("Location"))
			}
		}
	}
	for _, path := range []string{"/benchmarks", "/benchmarks?sample=ci&utm_source=docs", "/rust/benchmarks?sample=ci", "/benchmarks?go-get=1&sample=ci"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 200 || w.Header().Get("Location") != "" {
			t.Errorf("%s: unexpected redirect or failure: %d", path, w.Code)
		}
	}
}

func TestJetHTTPTutorial(t *testing.T) {
	h := benchmarkSite(t.Context())
	for _, path := range []string{"/", "/docs", "/go", "/examples", "/jethttp"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		_, main, _ := strings.Cut(w.Body.String(), "<main")
		main, _, _ = strings.Cut(main, "</main>")
		if path == "/jethttp" {
			if !strings.Contains(main, "go run shanraq.com/examples/jethttp@"+goVersion) || !strings.Contains(main, "404 Not Found") || !strings.Contains(main, "MaxInFlight") {
				t.Error("missing tutorial commands or code")
			}
		} else if !strings.Contains(main, `href="/jethttp"`) {
			t.Errorf("missing tutorial link on %s", path)
		}
	}
}
