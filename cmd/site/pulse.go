package main

import (
	_ "embed"
	"strings"

	"shanraq.com/assets"
	template "shanraq.com/jettmpl/layout"
)

// Build from the MIT workspace in blood/ with Blood 0.0.28:
// blood build pulse.evaluate --release --target wasm32-unknown-unknown --emit cdylib -o ../cmd/site/pulse.wasm
//
//go:embed pulse.wasm
var pulseModule []byte

// Use the actual brand asset inside a shadow root so the renderer can read
// its animation clock. Serve the embedded CSS separately under the site CSP.
// Both parts come exclusively from the compiled-in brand, never a request.
func splitPulse() (template.HTML, []byte) {
	data, err := assets.Public.ReadFile("brand/readme-pulse.svg")
	if err != nil {
		panic(err)
	}
	var svg, css strings.Builder
	src := string(data)
	for {
		part, rest, ok := strings.Cut(src, "<style>")
		svg.WriteString(part)
		if !ok {
			break
		}
		rules, tail, closed := strings.Cut(rest, "</style>")
		if !closed {
			panic("unclosed style in readme-pulse.svg")
		}
		css.WriteString(rules)
		src = tail
	}
	const scale = "transform: scale(0.85); transform-origin: 200px 200px;"
	css.WriteString("svg[role=img]{display:block;width:100%;height:auto} .mark-scale{" + scale + "}")
	return template.HTML(strings.Replace(svg.String(), `style="`+scale+`"`, `class="mark-scale"`, 1)), []byte(css.String())
}

var pulseSVG, pulseStyles = splitPulse()
