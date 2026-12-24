package main

import (
	"strings"

	"shanraq.com/examples/shop"
	"shanraq.com/jethttp/web"
)

// Share the storefront, but expose only a tab-local checkout on the docs origin.
// No account endpoints, registration form, database, or admin resources here.
func registerShopPreview(mux *web.Routes) {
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
		`href="/shop.css"`, `href="/examples/shop/shop.css?v=payments-13"`,
		`src="/cart.js"`, `src="/examples/shop/cart.js?v=payments-13"`,
		`src="/shop.js"`, `src="/examples/shop/shop.js?v=payments-13"`,
		`src="/experience.js"`, `src="/examples/shop/experience.js?v=payments-13"`,
		`src="/dashboard.js"`, `src="/examples/shop/dashboard.js?v=payments-13"`,
		`src="/account.js"`, `src="/static/tea-preview.js?v=payments-13"`,
		`class="brand" href="/"`, `class="brand" href="/examples"`,
		`id="all" href="/"`, `id="all" href="/examples/shop"`,
		`Practice checkout only. No payment or shipping.`, `Orders stay in this tab. No payment or shipping. <a href="/docs#start">Build a website →</a>`,
	).Replace(html) + "</body></html>"
	serve := func(path, contentType string, data []byte) {
		mux.Handle("GET "+base+path, func(w *web.Response, r *web.Request) {
			if path == "/products/{id}" {
				id := shop.ProductID(strings.TrimPrefix(r.URL.Path, base+"/products/"))
				if id < 1 || id > 6 {
					w.WriteHeader(404)
					return
				}
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("X-Robots-Tag", "noindex")
			if strings.HasPrefix(contentType, "text/html") {
				w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; img-src 'self' data:")
			}
			w.Write(data)
		})
	}
	for _, path := range []string{"", "/products/{id}"} {
		serve(path, "text/html; charset=utf-8", []byte(html))
	}
	serve("/owner.txt", "text/plain; charset=utf-8", read("owner.txt"))
	serve("/privacy.txt", "text/plain; charset=utf-8", read("privacy.txt"))
	serve("/terms.txt", "text/plain; charset=utf-8", read("terms.txt"))
	serve("/shop.css", "text/css; charset=utf-8", read("shop.css"))
	serve("/operations.js", "text/javascript; charset=utf-8", read("operations.js"))
	serve("/shop.js", "text/javascript; charset=utf-8", read("shop.js"))
	serve("/cart.js", "text/javascript; charset=utf-8", read("cart.js"))
	serve("/dashboard.js", "text/javascript; charset=utf-8", read("dashboard.js"))
	serve("/experience.js", "text/javascript; charset=utf-8", read("experience.js"))
	for _, name := range []string{"assam.webp", "jasmine.webp", "rooibos.webp"} {
		serve("/"+name, "image/webp", read(name))
	}
}
