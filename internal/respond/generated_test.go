package respond

import (
	"encoding/json/jsontext"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type generatedValue struct{ Value string }

func (generatedValue) ShanraqJSONEncoder() func([]byte, generatedValue) ([]byte, error) {
	return func(dst []byte, v generatedValue) ([]byte, error) {
		return jsontext.AppendQuote(dst, v.Value)
	}
}

type overridden generatedValue

func (overridden) ShanraqJSONEncoder() func([]byte, overridden) ([]byte, error) {
	panic("custom marshaling must take precedence")
}
func (*overridden) MarshalJSON() ([]byte, error) { return []byte(`"custom"`), nil }

func TestGeneratedSelection(t *testing.T) {
	type wrapper struct {
		generatedValue
		Extra string
	}
	if generated[wrapper]() != nil || generated[*generatedValue]() != nil || ListEncoder[overridden]() != nil {
		t.Fatal("selected encoder for a different wire representation")
	}
	fail := func(_ http.ResponseWriter, _ *http.Request, err error) { t.Fatal(err) }
	for _, tc := range []struct {
		handler http.Handler
		status  int
		want    string
	}{
		{JSON(201, func(*http.Request) (generatedValue, error) { return generatedValue{"one"}, nil }, fail), 201, `"one"`},
		{JSON(200, func(*http.Request) (overridden, error) { return overridden{"secret"}, nil }, fail), 200, `"custom"`},
		{JSON(204, func(*http.Request) (generatedValue, error) { return generatedValue{"ignored"}, nil }, fail), 204, ""},
	} {
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != tc.status || w.Body.String() != tc.want {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
}

func TestGeneratedList(t *testing.T) {
	for _, tc := range []struct {
		rows   []generatedValue
		status int
		want   string
	}{
		{nil, 200, "[]"},
		{[]generatedValue{{"one"}, {"two"}}, 200, `["one","two"]`},
		{[]generatedValue{{strings.Repeat("x", maxBufferCap+1)}, {"\xff"}}, 500, "failed"},
		{[]generatedValue{{"three"}}, 200, `["three"]`},
	} {
		h := Encoded(200, func(*http.Request) ([]generatedValue, error) { return tc.rows, nil }, func(w http.ResponseWriter, _ *http.Request, err error) {
			if err == nil {
				t.Fatal("missing encoding error")
			}
			w.WriteHeader(500)
			_, _ = w.Write([]byte("failed"))
		}, ListEncoder[generatedValue]())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != tc.status || w.Body.String() != tc.want {
			t.Fatalf("got %d %.60s", w.Code, w.Body)
		}
	}
}
