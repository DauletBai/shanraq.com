package main

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
)

func TestBenchmarkSnapshot(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	get := func(path string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	page := get("/benchmarks")
	for _, anchor := range []string{"performance-optimization-ii", "generated-json-benchmarks", "http-routing-and-memory", "concurrency-and-scalability"} {
		if !strings.Contains(page, "/docs/performance.md#"+anchor) {
			t.Errorf("missing link to %s", anchor)
		}
	}
	for _, path := range []string{"/static/benchmarks.json", "/static/benchmarks.css", "/static/benchmarks.js"} {
		if !strings.Contains(page, path) || get(path) == "" {
			t.Fatal(path)
		}
	}
	// SHA-256 recorded by the linked comparison job, before publication.
	raw := get("/static/benchmarks.json")
	if fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) != "96c3194f31bf366a80a33bb7f793805d1492f268cb88e16992d4e4f5f0916e57" {
		t.Fatal("snapshot differs from the CI artifact")
	}
	var r struct {
		Revision string `json:"revision"`
		Run      string `json:"run"`
		Requests int    `json:"requests"`
		Warmup   int    `json:"warmup"`
		Cold     []struct {
			Server string    `json:"server"`
			Route  string    `json:"route"`
			First  []float64 `json:"first_us"`
			Launch []float64 `json:"launch_us"`
		} `json:"cold"`
		Groups []struct {
			Server  string               `json:"server"`
			Route   string               `json:"route"`
			Workers int                  `json:"workers"`
			Runs    []map[string]float64 `json:"runs"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Revision) != 40 || !strings.Contains(page, "git checkout "+r.Revision) || r.Run == "" || r.Requests != 10000 || r.Warmup != 500 {
		t.Fatal("snapshot and reproduction instructions disagree")
	}
	type key struct {
		server, route string
		workers       int
	}
	want := map[key]bool{}
	for _, name := range []string{"Shanraq", "net-http", "Chi-v5.5.0", "Gin-v1.12.0", "Echo-v5.5.0", "Fiber-v3.7.0", "Goravel-Gin-v1.18.1"} {
		for _, route := range []string{"/items/42", "/items"} {
			for _, workers := range []int{0, 1, 8} {
				want[key{name, route, workers}] = true
			}
		}
	}
	for _, c := range r.Cold {
		k := key{c.Server, c.Route, 0}
		if !want[k] || len(c.First) != 7 || len(c.Launch) != 7 {
			t.Fatal(k)
		}
		delete(want, k)
		for i, v := range c.First {
			if v <= 0 || v > c.Launch[i] {
				t.Fatal(k, i)
			}
		}
	}
	for _, g := range r.Groups {
		k := key{g.Server, g.Route, g.Workers}
		if !want[k] || len(g.Runs) != 7 {
			t.Fatal(k)
		}
		delete(want, k)
		for i, v := range g.Runs {
			if v["rps"] <= 0 || v["bytes"] <= 0 || v["allocs"] <= 0 || v["p50_us"] <= 0 || v["p50_us"] > v["p95_us"] || v["p95_us"] > v["p99_us"] {
				t.Fatal(k, i, v)
			}
		}
	}
	if len(want) > 0 {
		t.Fatal("missing results", want)
	}
}

func TestJSONCommandReference(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/cli", nil))
	for _, part := range []string{`href="#json"`, `<section id="json">`, "shnrq json products", "internal/products/json_gen.go"} {
		if !strings.Contains(w.Body.String(), part) {
			t.Errorf("missing CLI reference %s", part)
		}
	}
}
