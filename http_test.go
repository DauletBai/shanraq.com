package shanraq_test

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"shanraq.com"
	"shanraq.com/config"
)

func TestDecode(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"name":"Abai"}`, 200}, {`{"Name":"Abai"}`, 400}, {`{"name":"x","name":"y"}`, 400},
		{`null`, 400}, {"", 400}, {`{} {}`, 400}, {`{"id":1}`, 400}, {`{"name":1}`, 400},
		{strings.Repeat(" ", 40), 413},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		got, err := shanraq.Decode[payload](r, 32)
		if tc.status == 200 {
			if err != nil || got.Name != "Abai" {
				t.Fatalf("got %+v %v", got, err)
			}
		} else if p, ok := errors.AsType[*shanraq.Problem](err); !ok || p.Status != tc.status {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}

func TestHTTPAdapters(t *testing.T) {
	page := template.Must(template.New("page").Parse("hello {{.}}"))
	broken := template.Must(template.New("page").Parse("partial {{.Missing}}"))
	data := func(*http.Request) (string, error) { return "<b>", nil }
	for _, tc := range []struct {
		h      http.Handler
		status int
		want   string
	}{
		{shanraq.HTML(page, "page", data), 200, "hello &lt;b&gt;"},
		{shanraq.HTML(broken, "page", data), 500, `{"error":"internal_error"}`},
		{shanraq.JSON(200, func(*http.Request) (string, error) { return "", errors.New("private") }), 500, `{"error":"internal_error"}`},
		{shanraq.JSON(200, func(*http.Request) (string, error) {
			return "", fmt.Errorf("wrapped: %w", &shanraq.Problem{Status: 409, Code: "conflict"})
		}), 409, `{"error":"conflict"}`},
	} {
		w := httptest.NewRecorder()
		tc.h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != tc.status || w.Body.String() != tc.want {
			t.Errorf("got %d %s", w.Code, w.Body)
		}
	}
}

func TestChain(t *testing.T) {
	var order string
	middleware := func(s string) func(http.Handler) http.Handler {
		return func(h http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order += s
				h.ServeHTTP(w, r)
				order += s
			})
		}
	}
	h := shanraq.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { order += "h" }), middleware("a"), middleware("b"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	if order != "abhba" {
		t.Error(order)
	}
}

func TestDecodeStream(t *testing.T) {
	const valid = `{"name":"test"}`
	for _, tc := range []struct {
		input io.Reader
		code  string
	}{
		{iotest.OneByteReader(strings.NewReader(valid)), ""},
		{iotest.OneByteReader(strings.NewReader(valid + " ")), "body_too_large"},
		{iotest.OneByteReader(strings.NewReader("!" + valid)), "body_too_large"},
		{io.MultiReader(strings.NewReader("{"), iotest.ErrReader(io.ErrUnexpectedEOF)), "unreadable_body"},
		{io.MultiReader(strings.NewReader(valid), iotest.ErrReader(io.ErrUnexpectedEOF)), "unreadable_body"},
		{iotest.OneByteReader(strings.NewReader("{}{}")), "invalid_json"},
	} {
		r := httptest.NewRequest("POST", "/", tc.input)
		r.Header.Set("Content-Type", "application/json")
		out, err := shanraq.Decode[map[string]string](r, int64(len(valid)))
		if tc.code == "" {
			if err != nil || out["name"] != "test" {
				t.Fatal(out, err)
			}
		} else if p, ok := errors.AsType[*shanraq.Problem](err); !ok || p.Code != tc.code {
			t.Fatalf("got %v, want %s", err, tc.code)
		}
	}
}

func TestProductionHandlerNeedsHosts(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("production handler started without allowed hosts")
		}
	}()
	shanraq.Handler(config.HTTP{Production: true}, http.NotFoundHandler())
}
