package main

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/api"
)

var updateHistory = flag.Bool("update-history", false, "record revisions of public site content")

// Render a deterministic anonymous production visit. No private catalog,
// analytics file or waitlist is opened by this fixture.
func TestPageHistory(t *testing.T) {
	t.Setenv("SITE_KIT_DIR", "enabled")
	t.Setenv("SITE_STATS_DIR", "enabled")
	t.Setenv("SITE_STORE_DIR", "")
	mux := new(shanraq.Mux)
	h := configuredSite(t.Context(), mux, api.New(mux, "Tea API", "v1"), true, &waitlist{path: "enabled", production: true}, checkoutConfig{})
	get := func(path string) []byte {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.Bytes()
	}
	var sitemap struct {
		URLs []struct {
			Loc  string `xml:"loc"`
			Date string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(get("/sitemap.xml"), &sitemap); err != nil {
		t.Fatal(err)
	}
	old := pageHistory()
	next := map[string]pageRevision{}
	today := time.Now().UTC().Format(time.DateOnly)
	for _, u := range sitemap.URLs {
		path := strings.TrimPrefix(u.Loc, origin)
		if path == "/store" {
			if u.Date != "" {
				t.Fatal("runtime catalog cannot use a build date")
			}
			continue
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(get(path)))
		rev := old[path]
		if rev.Digest != digest {
			if !*updateHistory {
				t.Errorf("%s changed, run go generate ./cmd/site", path)
			}
			rev = pageRevision{today, digest}
		}
		if _, err := time.Parse(time.DateOnly, rev.Date); err != nil || (!*updateHistory && u.Date != rev.Date) {
			t.Errorf("invalid lastmod for %s", path)
		}
		next[path] = rev
	}
	if *updateHistory && !t.Failed() {
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile("history.json", append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	} else if len(next) != len(old) {
		t.Error("outdated sitemap history")
	}
}
