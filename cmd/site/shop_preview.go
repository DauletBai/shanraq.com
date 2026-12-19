package main

import (
	"net/http"
	"strings"

	"shanraq.com"
	"shanraq.com/examples/shop"
)

// Share the storefront, but expose only a tab-local checkout on the docs origin.
// No account endpoints, registration form, database, or admin resources here.
func registerShopPreview(mux shanraq.Registrar) {
	const base = "/examples/shop"
	read := func(name string) []byte {
		data, err := shop.Files.ReadFile("public/" + name)
		if err != nil {
			panic(err)
		}
		return data
	}
	html, _, found := strings.Cut(string(read("index.html")), `<dialog id="panel"`)
	if !found {
		panic("shop account panel missing")
	}
	html = strings.NewReplacer(
		`<body>`, `<body data-base="/examples/shop">`,
		`href="/shop.css"`, `href="/examples/shop/shop.css?v=rewards-5"`,
		`src="/shop.js"`, `src="/examples/shop/shop.js?v=rewards-5"`,
		`src="/account.js"`, `src="/static/tea-preview.js?v=rewards-5"`,
		`class="brand" href="/"`, `class="brand" href="/examples"`,
		`id="all" href="/"`, `id="all" href="/examples/shop"`,
		`Practice checkout only. No payment or shipping.`, `Orders stay in this tab. No payment or shipping. <a href="/cli#ecommerce">Get the starter →</a>`,
	).Replace(html) + "</body></html>"
	serve := func(path, contentType string, data []byte) {
		mux.HandleFunc("GET "+base+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("X-Robots-Tag", "noindex")
			w.Write(data)
		})
	}
	for _, path := range []string{"", "/products/1", "/products/2", "/products/3", "/products/4", "/products/5", "/products/6"} {
		serve(path, "text/html; charset=utf-8", []byte(html))
	}
	serve("/shop.css", "text/css; charset=utf-8", read("shop.css"))
	serve("/operations.js", "text/javascript; charset=utf-8", read("operations.js"))
	serve("/shop.js", "text/javascript; charset=utf-8", read("shop.js"))
}
