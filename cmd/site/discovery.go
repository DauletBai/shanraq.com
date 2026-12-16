package main

import (
	"encoding/xml"
	"io"
	"net/http"

	"shanraq.com"
)

type pageMetadata struct {
	Path, Description string
}

var publicPages = map[string]*pageMetadata{
	"home":       {"/", "Build Go web applications with Shanraq. Explore typed APIs, HTML templates, PostgreSQL, background jobs and deployment tools built on the Go standard library."},
	"docs":       {"/docs", "Install Shanraq and build a Go service. Learn routing, authentication, PostgreSQL transactions, cluster monitoring and safe deployments."},
	"examples":   {"/examples", "Try live Go handlers and compare an HTML tea menu with its JSON API. Run deployment and recovery exercises locally."},
	"cli":        {"/cli", "Use shnrq to generate a Go project, run tests, verify readiness, roll out a canary release and recover failed replicas."},
	"benchmarks": {"/benchmarks", "Compare nine Go HTTP configurations across 21 rounds on Apple M2. Inspect cold starts, warm throughput and HTTP/2 tail latency on Linux."},
	"studio":     {"/studio", "Preview Shanraq Studio Desktop, optional AI assistance and Shanraq Admin. Try a SaaS workspace in the browser sandbox."},
	"desktop":    {"/studio/desktop", "Generate a marketplace, manage a SaaS subscription, rehearse a deployment and prepare a client handover with Shanraq Studio Desktop."},
	"admin":      {"/studio/admin", "Explore Shanraq Admin through a marketplace example. Manage sellers, test approvals, publish a team page and plan recovery."},
	"store":      {"/store", "Browse the free Shanraq Go framework, commercial Studio Desktop with Shanraq Admin and the forthcoming Go bookstore tutorial."},
	"waitlist":   {waitPath, "Join the free Shanraq Studio Desktop waitlist for launch pricing and supported platforms. Try the sandbox before signing up."},
}

func registerDiscovery(mux *shanraq.Mux, paths []string) {
	const origin = "https://shanraq.com"
	type entry struct {
		Location string `xml:"loc"`
	}
	sitemap := struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []entry  `xml:"url"`
	}{}
	for _, path := range paths {
		sitemap.URLs = append(sitemap.URLs, entry{Location: origin + path})
	}
	body, err := xml.MarshalIndent(sitemap, "", "  ")
	if err != nil {
		panic(err)
	}
	mux.HandleFunc("GET /sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = io.WriteString(w, xml.Header+string(body)+"\n")
	})
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "User-agent: *\nAllow: /\nSitemap: "+origin+"/sitemap.xml\n")
	})
}
