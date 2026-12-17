package main

import (
	"encoding/json/v2"
	"html/template"
	"io"
	"net"
	"net/http"

	"shanraq.com"
)

type server interface {
	Serve(net.Listener) error
	Close() error
}

type workload struct {
	name, path, body, media, want string
}

type target struct {
	name   string
	server server
	tests  []workload
}

type item struct {
	ID string `json:"id"`
}

var lookup = workload{"json", "/items/42", "", "application/json", `{"id":"42"}`}

func lookupHandler() http.Handler {
	return shanraq.JSON(200, func(r *http.Request) (item, error) {
		return item{r.PathValue("id")}, nil
	})
}

// Use identical Shanraq routes in the release and working tree comparisons.
func shanraqTarget(name string, list []item) target {
	return jsonTarget(name, shanraqRoutes(list))
}

func shanraqRoutes(list []item) *shanraq.Mux {
	app := new(shanraq.Mux)
	app.Handle("GET /items/{id}", lookupHandler())
	if list != nil {
		app.Handle("GET /items", shanraq.JSON(200, func(*http.Request) ([]item, error) {
			return list, nil
		}))
	}
	return app
}

// Use the same control handler in the standard and extended comparisons.
func writeItem(w http.ResponseWriter, id string) {
	writeJSON(w, item{id})
}

func writeJSON[T any](w http.ResponseWriter, value T) {
	sendJSON(w, value, true)
}

func sendJSON[T any](w http.ResponseWriter, value T, nosniff bool) {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	h := w.Header()
	h["Content-Type"] = []string{"application/json"}
	if nosniff {
		h["X-Content-Type-Options"] = []string{"nosniff"}
	}
	_, _ = w.Write(data)
}

func jsonTarget(name string, h http.Handler) target {
	return target{name, &http.Server{Handler: h}, []workload{lookup}}
}

func jsonPair() []target {
	const pattern = "GET /items/{id}"
	app, standard := http.NewServeMux(), http.NewServeMux()
	app.Handle(pattern, lookupHandler())
	standard.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		writeItem(w, r.PathValue("id"))
	})
	return []target{jsonTarget("Shanraq", app), jsonTarget("net-http", standard)}
}

func local() target {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Hello, Shanraq!")
	})
	mux.Handle("GET /items/{id}", lookupHandler())
	mux.Handle("POST /items", shanraq.JSON(200, func(r *http.Request) (item, error) {
		return shanraq.Decode[item](r, 1024)
	}))
	page := template.Must(template.New("menu").Parse(`<h1>{{.Title}}</h1><ul>{{range .Items}}<li>{{.}}</li>{{end}}</ul>`))
	type menu struct {
		Title string
		Items []string
	}
	mux.Handle("GET /menu", shanraq.HTML(page, "menu", func(*http.Request) (menu, error) {
		return menu{"Tea & coffee", []string{"Mint", "Black", "Green"}}, nil
	}))
	return target{"Shanraq", &http.Server{Handler: mux}, []workload{
		{"text", "/hello", "", "text/plain", "Hello, Shanraq!"},
		lookup,
		{"decode", "/items", lookup.want, lookup.media, lookup.want},
		{"template", "/menu", "", "text/html", "<h1>Tea &amp; coffee</h1><ul><li>Mint</li><li>Black</li><li>Green</li></ul>"},
	}}
}
