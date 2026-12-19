// Package shop holds the editable e-commerce starter distributed with shnrq.
package shop

import "embed"

// Files keeps the demo and generated projects on the same source.
//
//go:embed _app/*.go public migrations go.mod.tmpl go.sum.tmpl demo.sh _app/README.md
var Files embed.FS
