package main

import (
	"encoding/json"
	"encoding/xml"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/api"
)

func TestSiteAssetRevalidation(t *testing.T) {
	h := benchmarkSite(t.Context())
	for _, path := range []string{"/assets/pulse-line.svg", "/static/settlement.csv", "/static/lifecycle.csv", "/static/rtgs.csv", "/static/recovery.csv", "/static/rust-financial.json", "/static/rust-groups.json", "/static/rust-cluster.json", "/static/rust-parallel.json", "/static/rust-pipeline.json", "/static/rust-io.json", "/static/rust-cross.json", "/static/rust-delivery.json", "/static/rust-writer.json", "/static/rust-hyper-history.json", "/static/rust-quorum-http.json", "/static/rust-distributed-http.json", "/static/rust-engine-recovery.json", "/static/rust-engine-commit.json", "/static/rust-engine-commit-capacity.json", "/static/rust-engine.json", "/static/rust-engine-capacity.json", "/static/settlement.js", "/static/ecosystem.css", "/static/site.css", "/assets/theme.js", "/static/benchmarks-current.json", "/static/go-book-cover.jpg", "/assets/brand/shanraq.svg"} {
		first := httptest.NewRecorder()
		h.ServeHTTP(first, httptest.NewRequest("GET", path, nil))
		tag := first.Header().Get("ETag")
		if first.Code != 200 || first.Body.Len() == 0 || tag == "" {
			t.Fatalf("%s missing asset or validator", path)
		}
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("If-None-Match", tag)
		again := httptest.NewRecorder()
		h.ServeHTTP(again, req)
		if again.Code != 304 || again.Body.Len() != 0 || again.Header().Get("ETag") != tag {
			t.Fatalf("%s failed revalidation with status %d", path, again.Code)
		}
		t.Logf("%s %d bytes, revalidated with no body", path, first.Body.Len())
	}
	if _, err := publicFiles.Open("templates/layout.html"); err == nil {
		t.Fatal("public filesystem contains templates")
	}
}

func TestProductionDiscovery(t *testing.T) {
	mux := new(shanraq.Mux)
	h := siteHandler(t.Context(), mux, api.New(mux, "Tea API", "v1"), true)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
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
	if robots.Code != http.StatusOK || !strings.Contains(robots.Body.String(), "Sitemap: https://shanraq.com/sitemap.xml") {
		t.Fatalf("bad robots response: %d %s", robots.Code, robots.Body)
	}
	sitemap := get("/sitemap.xml")
	if sitemap.Code != http.StatusOK || !strings.HasPrefix(sitemap.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("bad sitemap response: %d %v", sitemap.Code, sitemap.Header())
	}
	var parsed struct {
		XMLName   xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		Locations []string `xml:"url>loc"`
	}
	if err := xml.Unmarshal(sitemap.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{waitPath: true, "/": true, "/go": true, "/rust": true, "/rust/docs": true, "/rust/benchmarks": true, "/rust/studio": true, "/rust/store": true, "/rust/cli": true, "/examples/settlement": true, "/docs": true, "/examples": true, "/cli": true, "/benchmarks": true, "/store": true, "/studio": true, "/studio/desktop": true, "/studio/admin": true, "/examples/catalog": true}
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
			Context               string `json:"@context"`
			URL, Name, InLanguage string
			MainEntity            struct{ ProgrammingLanguage string }
		}
		if len(m) != 2 || json.Unmarshal([]byte(m[1]), &schema) != nil || schema.Context != "https://schema.org" || schema.URL != loc || schema.InLanguage != "en" || !strings.Contains(body, "<title>"+schema.Name+"</title>") || (u.Path == "/go" && schema.MainEntity.ProgrammingLanguage != "Go") {
			t.Errorf("invalid JSON-LD on %s", loc)
		}
		cardPath := "/static/shanraq-card.png"
		if u.Path == "/" || strings.HasPrefix(u.Path, "/rust") || u.Path == "/examples/settlement" {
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
		if p := get(u.Path); p.Code != http.StatusOK || !strings.HasPrefix(p.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("unavailable sitemap entry %s: %d", loc, p.Code)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing entries: %v", want)
	}
}
