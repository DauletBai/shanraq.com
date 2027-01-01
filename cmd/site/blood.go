package main

import (
	_ "embed"

	"shanraq.com/jethttp/web"
)

//go:embed loom.wasm
var loomModule []byte

// Only the example and its local measurement page compile WebAssembly.
func loomPage(page web.Handler) web.Handler {
	return func(w *web.Response, r *web.Request) {
		const policy = "Content-Security-Policy"
		w.Header().Set(policy, w.Header().Get(policy)+"; script-src 'self' 'wasm-unsafe-eval'")
		page(w, r)
	}
}

var bloodSamples = []sample{
	{"Time", "/examples/loom", `namespace scene

pub fn phase(ms: u32) -> u32 {
    let t = shanraq.time.advance(0, ms, 12000)
    shanraq.time.wave(t * 2048 / 12000)
}

test "loop seam" {
    assert phase(0) == phase(12000)
}`},
	{"Geometry", "/blood/docs#geometry", `namespace scene

pub fn midpoint() -> shanraq.geometry.Point {
    let line = shanraq.geometry.Segment {
        a: shanraq.geometry.Point { x: 0, y: 0 },
        b: shanraq.geometry.Point { x: 400, y: 240 }
    }
    line.at(1, 2)
}`},
	{"Input", "/blood/docs#input", `namespace scene

pub fn response(active: bool) -> u32 {
    let state = shanraq.input.transition(
        0, active, 16
    )
    // The low byte holds the intensity.
    state & 255
}`},
}
