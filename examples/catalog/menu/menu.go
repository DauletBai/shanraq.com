// Package menu demonstrates two representations of the same catalog.
package menu

import (
	"embed"
	"html/template"
	"net/http"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/kz"
	"shanraq.com/security"
)

//go:embed menu.css
var styles embed.FS

//go:embed menu.html
var source string

type item struct {
	Name string `json:"name"`
	Tiyn int64  `json:"price_tiyn"` // 100 tiyn equal one Kazakhstani tenge (KZT).
}
type menu struct {
	Currency string `json:"currency"`
	Title    string `json:"title"`
	Items    []item `json:"items"`
}

func load(*http.Request) (menu, error) {
	return menu{"KZT", "Tea menu", []item{
		{"Milk tea", 65000}, {"Sea buckthorn tea", 120000}, {"Millet tea", 95000}, {"Mint tea", 80000},
	}}, nil
}

// Register mounts the HTML catalog at path and its JSON representation at /api/menu.
func Register(mux shanraq.Registrar, path string) {
	base := template.Must(template.New("menu").Funcs(template.FuncMap{"price": kz.Tenge, "siteExample": func() bool { return path == "/examples/catalog" }}).ParseFS(assets.Files, "toggle.html"))
	page := template.Must(base.Parse(source))
	mux.Handle("GET /menu.css", security.Static(styles))
	mux.Handle("GET "+path, shanraq.HTML(page, "menu", load))
	mux.Handle("GET /api/menu", shanraq.JSON(http.StatusOK, load))
}
