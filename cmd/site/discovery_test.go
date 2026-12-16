package main

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/api"
)

func TestProductionDiscovery(t *testing.T) {
	mux := new(shanraq.Mux)
	h := siteHandler(t.Context(), mux, api.New(mux, "Tea API", "v1"), true)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	robots := get("/robots.txt")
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
	want := map[string]bool{waitPath: true, "/": true, "/docs": true, "/examples": true, "/cli": true, "/benchmarks": true, "/store": true, "/studio": true, "/studio/desktop": true, "/studio/admin": true, "/examples/catalog": true}
	seen := map[string]string{}
	for _, loc := range parsed.Locations {
		u, err := url.Parse(loc)
		if err != nil || u.Scheme != "https" || u.Host != "shanraq.com" || u.Fragment != "" || u.RawQuery != "" || !want[u.Path] {
			t.Fatalf("unexpected sitemap entry: %s", loc)
		}
		delete(want, u.Path)
		body := get(u.Path + "?utm_source=test").Body.String()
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
