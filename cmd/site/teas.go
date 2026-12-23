package main

import (
	"bytes"
	"context"
	"embed"
	"mime"
	"strconv"

	shnrq "shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource"
	"shanraq.com/validation"
)

//go:embed explorer/*
var explorer embed.FS

//go:embed teas.json
var teaSpec []byte

type teaInput struct {
	Name      string `json:"name"`
	Price     int64  `json:"price_tiyn"`
	Available bool   `json:"available"`
}
type tea struct {
	ID int64 `json:"id"`
	teaInput
}

func readTea(in shnrq.Input) (teaInput, shnrq.Reply) {
	var body struct {
		Name      string `json:"name"`
		Price     *int64 `json:"price_tiyn"`
		Available *bool  `json:"available"`
	}
	if err := in.Decode(&body); err != nil {
		return teaInput{}, shnrq.JSON(400, "invalid_json")
	}
	fields := map[string]string{}
	validation.Check(fields, "name", body.Name, validation.Required, validation.Text)
	if body.Price == nil {
		fields["price_tiyn"] = "required"
	} else if *body.Price < 0 {
		fields["price_tiyn"] = "min"
	}
	if body.Available == nil {
		fields["available"] = "required"
	}
	if len(fields) > 0 {
		return teaInput{}, shnrq.JSON(422, fields)
	}
	return teaInput{body.Name, *body.Price, *body.Available}, shnrq.Reply{}
}

// The explorer needs to know whether another page exists even when the
// final page is full. Read one extra row from the same snapshot.
type teaPage struct {
	*resource.Memory[tea, teaInput]
	next int64
}

func (p *teaPage) List(ctx context.Context, after int64, limit int) ([]tea, error) {
	rows, err := p.Memory.List(ctx, after, limit+1)
	if err == nil && len(rows) > limit {
		rows = rows[:limit]
		p.next = rows[limit-1].ID
	}
	return rows, err
}

// This disposable collection is separate from the public tea menu.
func demoAPI(ctx context.Context, mux *web.Routes) {
	store := resource.NewMemory(func(id int64, in teaInput) tea { return tea{id, in} })
	for _, in := range []teaInput{{"Milk tea", 65000, true}, {"Sea buckthorn tea", 120000, true}, {"Millet tea", 95000, false}, {"Mint tea", 80000, true}} {
		_, _ = store.Create(ctx, in)
	}
	for _, route := range resource.Routes("/api/v1/teas", store, readTea) {
		mux.Handle(route.Method+" "+route.Path, func(w *web.Response, r *web.Request) {
			if r.Method == "POST" || r.Method == "PUT" {
				kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || kind != "application/json" {
					web.Error(w, "Expected JSON", 415)
					return
				}
			} else if len(r.Body) > 0 {
				web.Error(w, "Unexpected body", 400)
				return
			}
			in := shnrq.Input{Method: route.Method, ID: r.ID, Path: []byte(r.URL.Path), Param: []byte(r.Param), Query: r.URL.Query(), Body: r.Body}
			var reply shnrq.Reply
			if route.Method == "GET" && route.Path == "/api/v1/teas" {
				page := &teaPage{Memory: store}
				reply = shnrq.CRUD(page, readTea).List(r.Context(), in)
				if page.next != 0 {
					w.Header().Set("X-Next-After", strconv.FormatInt(page.next, 10))
				}
			} else {
				reply = route.Handle(r.Context(), in)
			}
			w.Header().Set("Cache-Control", "no-store")
			if reply.IsJSON() {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(reply.Status)
			_, _ = w.Write(reply.Body)
		})
	}
	// Both files are embedded, immutable assets. API data is loaded by the
	// browser and never interpolated into this document.
	page, err := explorer.ReadFile("explorer/index.html")
	if err != nil {
		panic(err)
	}
	toggle, err := assets.Files.ReadFile("toggle.html")
	if err != nil {
		panic(err)
	}
	marker := []byte("<!-- theme-toggle -->")
	if bytes.Count(page, marker) != 1 {
		panic("explorer: expected one theme toggle")
	}
	mux.Handle("GET /api/docs", web.DirectHTML(bytes.Replace(page, marker, toggle, 1)))
	mux.Handle("GET /openapi.json", web.Asset("application/json", teaSpec))
	for _, ext := range []string{"css", "js"} {
		data, err := explorer.ReadFile("explorer/explorer." + ext)
		if err != nil {
			panic(err)
		}
		kind := "text/css"
		if ext == "js" {
			kind = "text/javascript"
		}
		mux.Handle("GET /api/docs/ui/explorer."+ext, web.Asset(kind, data))
	}
}
