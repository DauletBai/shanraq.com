package web

import (
	"html/template"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	page := template.Must(template.New("layout").Option("missingkey=error").Parse(`private prefix {{.Name}}`))
	for _, value := range []any{map[string]string{}, map[string]string{"Name": strings.Repeat("x", 4<<20)}, map[string]string{"Name": "\xff"}} {
		w := NewResponse("test")
		w.Header().Set("Cache-Control", "public")
		Render(w, 200, page, "layout", value)
		if w.Code != 500 || w.Body.String() != "Internal server error\n" || w.Failed() || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatal(w.Code, w.Body.Len())
		}
	}
	w := NewResponse("test")
	Render(w, 422, page, "layout", map[string]string{"Name": "<Go>"})
	if w.Code != 422 || w.Body.String() != "private prefix &lt;Go&gt;" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatal(w)
	}
}
