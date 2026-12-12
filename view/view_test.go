package view

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPages(t *testing.T) {
	files := fstest.MapFS{
		"layouts/base.html":     {Data: []byte(`{{block "title" .}}Default{{end}} {{template "partials/nav" .}} {{template "content" .}}`)},
		"partials/nav.html":     {Data: []byte(`{{upper "menu"}}`)},
		"pages/home.html":       {Data: []byte(`{{define "title"}}Home{{end}}{{.}}`)},
		"pages/users/show.html": {Data: []byte(`User`)},
	}
	set, err := Parse(files, "base", template.FuncMap{"upper": strings.ToUpper})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"home": "Home MENU &lt;b&gt;", "users/show": "Default MENU User"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := httptest.NewRecorder()
			Handler(set, name, func(*http.Request) (string, error) { return "<b>", nil })(w, httptest.NewRequest("GET", "/", nil))
			if w.Body.String() != want {
				t.Error(w.Body.String())
			}
		})
	}
	files["pages/bad.html"] = &fstest.MapFile{Data: []byte("{{")}
	if _, err := Parse(files, "base", nil); err == nil {
		t.Error("accepted broken page")
	}
}

func TestPublicPages(t *testing.T) {
	set, err := Parse(fstest.MapFS{
		"layouts/base.html":          {Data: []byte(`{{template "content" .}}`)},
		"pages/public/about-us.html": {Data: []byte("About us")},
		"pages/private.html":         {Data: []byte("Private")},
	}, "base", nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err = set.PublicPages(mux); err != nil {
		t.Fatal(err)
	}
	for path, status := range map[string]int{"/about-us": 200, "/private": 404} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Fatal(path, w.Code)
		}
	}
}
