package main

import (
	"archive/zip"
	"bytes"
	"html"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestBloodDistribution(t *testing.T) {
	h := benchmarkSite(t.Context())
	get := func(path string) *web.Response {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w
	}
	for _, p := range publicPages {
		w := get(p.Path)
		body := w.Body.String()
		allowed := p.Path == "/examples/loom" || p.Path == "/blood/benchmarks"
		if strings.Contains(w.Header().Get("Content-Security-Policy"), "'wasm-unsafe-eval'") != allowed || strings.Contains(body, `src="/static/loom.js"`) != allowed {
			t.Errorf("wrong WebAssembly scope on %s", p.Path)
		}
		if strings.Contains(body, "Baqbaq") || strings.Contains(body, "Resonance") {
			t.Errorf("unexpected private application name on %s", p.Path)
		}
		for _, attr := range regexp.MustCompile(`(?:href|src|action)="[^"]+"`).FindAllString(body, -1) {
			if strings.Contains(html.UnescapeString(attr), "Shan'raq") {
				t.Errorf("display brand in URL %s", attr)
			}
		}
	}
	if !strings.Contains(get("/blood").Body.String(), `"programmingLanguage":"Blood"`) {
		t.Error("missing Blood metadata")
	}
	if !strings.Contains(get("/").Body.String(), "Shan'raq Blood") {
		t.Error("missing display brand")
	}
	w := get("/static/loom.wasm")
	if w.Header().Get("Content-Type") != "application/wasm" || !bytes.HasPrefix(w.Body.Bytes(), []byte("\x00asm")) {
		t.Fatal("invalid Loom module")
	}
	w = get("/static/shanraq-blood.zip")
	if w.Header().Get("Content-Type") != "application/zip" {
		t.Fatal("wrong archive type")
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := strings.Fields(`LICENSE README.md Makefile workspace.blood package.blood
		core/README.md core/package.blood core/src/audio.blood core/src/geometry.blood
		core/src/input.blood core/src/time.blood src/engine.blood src/mark.blood
		examples/loom/package.blood examples/loom/src/loom.blood`)
	if len(z.File) != len(files) {
		t.Fatal("unexpected distribution contents")
	}
	for _, name := range files {
		f, err := z.Open("shanraq-blood/" + name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		src, err := os.ReadFile("../../blood/" + name)
		if err != nil || !bytes.Equal(got, src) {
			t.Errorf("%s: regenerate Blood archive", name)
		}
	}
}
