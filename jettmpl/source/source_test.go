package source

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestScopeAndOrder(t *testing.T) {
	p, err := New("main").Parse(`{{define "item"}}[{{.}}]{{end}}{{range $k,$v := .}}{{$k}}{{template "item" $v}}{{else}}empty{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := p.Execute(&b, map[string]int{"z": 3, "a": 2}); err != nil || b.String() != "a[2]z[3]" {
		t.Fatalf("%q: %v", b.String(), err)
	}
}

func TestErrors(t *testing.T) {
	failure := errors.New("test")
	p, err := New("main").Funcs(FuncMap{"fail": func() (string, error) { return "", failure }}).Parse(`{{fail}}`)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err = p.Execute(&b, nil); !errors.Is(err, failure) {
		t.Fatalf("helper: %v", err)
	}
	if _, err = p.Parse("bad\x00source"); err == nil {
		t.Error("accepted a NUL")
	}
	if _, err = p.Parse(`{{template "main" .}}`); err != nil {
		t.Fatal(err)
	}
	if err = p.Execute(&b, nil); err == nil {
		t.Error("unbounded recursion")
	}
}

func TestOptionalNumberInGeneratedSource(t *testing.T) {
	p, err := New("main").Parse(`const limit={{if .}}{{.}}{{else}}absent{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 8, 500} {
		var b strings.Builder
		if err := p.Execute(&b, &n); err != nil || b.String() != "const limit="+strconv.Itoa(n) {
			t.Fatalf("pointer rendered as %q: %v", b.String(), err)
		}
	}
}
