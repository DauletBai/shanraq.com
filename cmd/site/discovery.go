package main

import (
	"encoding/xml"
	"io"
	"net/http"

	"shanraq.com"
)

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
