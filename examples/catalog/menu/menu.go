// Package menu demonstrates HTML and JSON representations of a tea catalog.
package menu

import (
	_ "embed"
	"html"

	"shanraq.com/assets"
	"shanraq.com/jethttp/web"
	"shanraq.com/jettmpl"
	"shanraq.com/kz"
)

//go:embed menu.css
var styles []byte

//go:embed menu.html
var source string

//go:embed discovery.html
var discovery string

type item struct {
	Name string `json:"name"`
	Tiyn int64  `json:"price_tiyn"`
}
type menu struct {
	Currency string `json:"currency"`
	Title    string `json:"title"`
	Items    []item `json:"items"`
}

type listing struct {
	Title string
	Items []row
}

type row struct{ Name, Price string }

// Render the variable part once. Scripts, JSON-LD and the SVG toggle are
// fixed site assets, never supplied by the catalog or accepted as slots.
func render(path string, data menu) ([]byte, error) {
	page, err := jettmpl.CompileHTML[listing](source)
	if err != nil {
		return nil, err
	}
	list := listing{Title: data.Title, Items: make([]row, len(data.Items))}
	for i, it := range data.Items {
		list.Items[i] = row{it.Name, kz.Tenge(it.Tiyn)}
	}
	body, err := page.Render(list)
	if err != nil {
		return nil, err
	}
	toggle, err := assets.Files.ReadFile("toggle.html")
	if err != nil {
		return nil, err
	}
	meta := ""
	if path == "/examples/catalog" {
		meta = discovery
	}
	head := `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + html.EscapeString(data.Title) + ` · Shanraq.com</title>

<meta name="description" content="See Shan&#39;raq render an Almaty tea menu as HTML and JSON. Prices use Kazakhstani tenge, with 100 tiyn per tenge.">
` + meta + `<link rel="icon" href="/assets/brand/shanraq.svg">
<script src="/assets/theme.js"></script>
<link rel="stylesheet" href="/assets/theme.css">
<link rel="stylesheet" href="/menu.css">
<main>
<header><a class="brand" href="/"><img class="mark-red" src="/assets/brand/shanraq.svg" alt=""><img class="mark-white" src="/assets/brand/shanraq-light.svg" alt="">Shan'raq</a><span>Almaty · ` + html.EscapeString(data.Currency) + `</span>`
	return []byte(head + string(toggle) + "\n</header>\n" + string(body) + "</main>\n</html>\n"), nil
}

func Register(routes *web.Routes, path string) {
	data := menu{"KZT", "Tea menu", []item{{"Milk tea", 65000}, {"Sea buckthorn tea", 120000}, {"Millet tea", 95000}, {"Mint tea", 80000}}}
	page, err := render(path, data)
	if err != nil {
		panic(err)
	}
	routes.Handle("GET /menu.css", web.Asset("text/css; charset=utf-8", styles))
	routes.Handle("GET "+path, web.DirectHTML(page))
	routes.Handle("GET /api/menu", func(w *web.Response, r *web.Request) { web.JSON(w, 200, data) })
}
