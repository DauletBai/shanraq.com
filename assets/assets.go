// Package assets supplies the local brand and theme files used by Shanraq sites.
package assets

import "embed"

// Public contains only files intended for delivery to browsers.
//
//go:embed brand/jethttp/jethttp.png brand/shanraq.svg brand/shanraq-light.svg brand/readme-pulse.svg brand/readme-pulse-still.svg pulse-line.svg theme.css theme.js
var Public embed.FS

// Files contains assets shared by the website and generated projects.
//
//go:embed brand/shanraq.svg brand/shanraq-light.svg brand/readme-pulse.svg brand/readme-pulse-still.svg pulse-line.svg theme.css theme.js toggle.html
var Files embed.FS
