// Package admin serves disposable previews and separate PostgreSQL workspaces
// for generated JetHTTP models.
package admin

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"os"

	shnrq "shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource"
)

// Field describes a writable column. Join tables are managed separately.
type Field struct {
	Label    string   `json:"label,omitempty"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Nullable bool     `json:"nullable,omitempty"`
	Options  []string `json:"options,omitempty"`
	Target   string   `json:"target,omitempty"`
}

//go:embed index.html
var page []byte

//go:embed admin.css
var styles []byte

//go:embed admin.js
var script []byte

// PreviewPolicy is exclusively for Preview's two authenticated test identities.
// Never use these identity names to infer roles on a public server.
func PreviewPolicy() resource.Policy {
	return resource.ByRole(func(_ context.Context, subject string) string { return subject },
		map[string][]resource.Operation{
			"owner":  {resource.List, resource.Get, resource.Create, resource.Replace, resource.Delete},
			"viewer": {resource.List, resource.Get},
		})
}

// Preview listens on a random IPv4 loopback port. Secrets expire with the process.
// Use an in-memory store. Do not expose this port via a proxy.
func Preview(name string, fields []Field, actions shnrq.Resource) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	host := ln.Addr().String()
	owner, viewer := rand.Text(), rand.Text()
	srv, err := web.New([]string{host}, 64<<10, handler(name, fields, actions, host, owner, viewer))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Local admin preview  http://%s/\nOwner key   %s\nViewer key  %s\nStop with Ctrl+C to discard data and keys.\n", host, owner, viewer)
	return srv.Serve(ln)
}

func asset(kind string, b []byte) web.Handler {
	return func(w *web.Response, _ *web.Request) {
		w.Header().Set("Content-Type", kind+"; charset=utf-8")
		w.Write(b)
	}
}

func handler(name string, fields []Field, actions shnrq.Resource, host, owner, viewer string) web.Handler {
	var routes web.Routes
	logo, err := assets.Public.ReadFile("brand/shanraq.svg")
	if err != nil {
		panic(err)
	}
	routes.Handle("GET /mark.svg", asset("image/svg+xml", logo))
	routes.Handle("GET /", asset("text/html", page))
	routes.Handle("GET /admin.css", asset("text/css", styles))
	routes.Handle("GET /admin.js", asset("text/javascript", script))
	auth := func(next func(*web.Response, *web.Request, string)) web.Handler {
		return func(w *web.Response, r *web.Request) {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+host {
				web.Error(w, "Unexpected origin", 403)
				return
			}
			header := []byte(r.Header.Get("Authorization"))
			switch {
			case subtle.ConstantTimeCompare(header, []byte("Bearer "+owner)) == 1:
				next(w, r, "owner")
			case subtle.ConstantTimeCompare(header, []byte("Bearer "+viewer)) == 1:
				next(w, r, "viewer")
			default:
				web.Error(w, "Invalid preview key", 401)
			}
		}
	}
	routes.Handle("GET /model", auth(func(w *web.Response, r *web.Request, role string) {
		web.JSON(w, 200, map[string]any{"name": name, "fields": fields, "role": role})
	}))
	for _, ep := range actions.Routes("/records") {
		routes.Handle(ep.Method+" "+ep.Path, auth(func(w *web.Response, r *web.Request, role string) {
			if (r.Method == "POST" || r.Method == "PUT") && r.Header.Get("Content-Type") != "application/json" {
				web.Error(w, "Expected application/json", 415)
				return
			}
			reply := ep.Handle(r.Context(), shnrq.Input{Method: r.Method, ID: r.ID, Subject: role, Body: r.Body,
				Param: []byte(r.Param), Path: []byte(r.URL.Path), Query: r.URL.Query()})
			if ep.Path == "/records" && ep.Method == "GET" && reply.Status == 200 {
				writeRows(w, reply.Body)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(reply.Status)
			w.Write(reply.Body)
		}))
	}
	return routes.Compile()
}

// Send each value as its original JSON text. Even nested JSONB numbers and
// int64 arrays must survive editing an unrelated field in a JS browser.
func writeRows(w *web.Response, body []byte) {
	var rows []map[string]json.RawMessage
	if json.Unmarshal(body, &rows) != nil {
		web.Error(w, "Invalid model output", 500)
		return
	}
	out := make([]map[string]string, len(rows))
	for i, row := range rows {
		out[i] = make(map[string]string, len(row))
		for key, raw := range row {
			out[i][key] = string(raw)
		}
	}
	web.JSON(w, 200, out)
}
