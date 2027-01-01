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
		loom := p.Path == "/examples/loom" || p.Path == "/blood/benchmarks"
		flow := p.Path == "/blood"
		if strings.Contains(w.Header().Get("Content-Security-Policy"), "'wasm-unsafe-eval'") != (loom || flow) ||
			strings.Contains(body, `src="/static/loom.js?v=solar-1"`) != loom || strings.Contains(body, `src="/static/flow.js"`) != flow ||
			strings.Contains(body, `class="heartbeat"`) != flow {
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
	gallery := get("/examples/loom").Body.String()
	for _, scene := range []string{"threads", "orbit", "bloom", "tide", "sun"} {
		if strings.Count(gallery, `id="`+scene+`" role="tab" aria-controls="loom-scene"`) != 1 {
			t.Errorf("missing or duplicate Loom tab %s", scene)
		}
	}
	if strings.Count(gallery, `aria-selected="true"`) != 1 || strings.Count(gallery, `id="loom-time"`) != 1 {
		t.Error("Loom must start with one selected scene and one shared clock")
	}
	docs := get("/blood/docs").Body.String()
	example := regexp.MustCompile(`(?s)<section id="pulse">.*?<pre><code>(.*?)</code></pre>`).FindStringSubmatch(docs)
	engine, err := os.ReadFile("../../blood/src/engine.blood")
	if err != nil {
		t.Fatal(err)
	}
	if len(example) != 2 || !strings.Contains(string(engine), html.UnescapeString(example[1])) {
		t.Error("Pulse walkthrough must match the executable Blood test")
	}
	styles := get("/static/pulse.css")
	if !strings.HasPrefix(styles.Header().Get("Content-Type"), "text/css") || !strings.Contains(styles.Body.String(), "heartbeat 1.83s") ||
		strings.Contains(string(pulseSVG), "style=") || strings.Contains(string(pulseSVG), "<style") {
		t.Fatal("expected the shared pulse clock without inline styles")
	}
	pulse := get("/static/pulse.wasm")
	if pulse.Header().Get("Content-Type") != "application/wasm" || !bytes.HasPrefix(pulse.Body.Bytes(), []byte("\x00asm")) || !bytes.Contains(pulse.Body.Bytes(), []byte("pulse_eval")) {
		t.Fatal("invalid Blood pulse module")
	}
	w := get("/static/loom.wasm")
	if w.Header().Get("Content-Type") != "application/wasm" || !bytes.HasPrefix(w.Body.Bytes(), []byte("\x00asm")) {
		t.Fatal("invalid Loom module")
	}
	for _, symbol := range []string{"loom_word", "loom_dot", "loom_field", "loom_sun"} {
		if !bytes.Contains(w.Body.Bytes(), []byte(symbol)) {
			t.Errorf("missing Loom export %s", symbol)
		}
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
		examples/loom/package.blood examples/loom/src/loom.blood examples/loom/src/solar.blood`)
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
