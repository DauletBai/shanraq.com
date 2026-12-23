package tcp

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"

	"shanraq.com/internal/jethttp"
)

// Keep media selection private and the JSON reply layout allocation-free.
type mediaType uint8

const (
	pageHTML mediaType = iota + 1
	webHTML
	styleCSS
	scriptJS
	imageSVG
	imagePNG
	imageJPEG
	imageWebP
)
const restrict = "frame-ancestors 'none'; base-uri 'none'; form-action 'none'\r\nReferrer-Policy: no-referrer\r\n"

var mediaHeaders = [...]string{
	pageHTML:  "Content-Type: text/html; charset=utf-8\r\nContent-Security-Policy: default-src 'none'; " + restrict,
	webHTML:   "Content-Type: text/html; charset=utf-8\r\nContent-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " + restrict,
	styleCSS:  "Content-Type: text/css; charset=utf-8\r\n",
	scriptJS:  "Content-Type: text/javascript; charset=utf-8\r\n",
	imageSVG:  "Content-Type: image/svg+xml\r\nContent-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox; " + restrict,
	imagePNG:  "Content-Type: image/png\r\n",
	imageJPEG: "Content-Type: image/jpeg\r\n",
	imageWebP: "Content-Type: image/webp\r\n",
}
var assetTypes = map[string]mediaType{".css": styleCSS, ".js": scriptJS, ".svg": imageSVG, ".png": imagePNG, ".jpg": imageJPEG, ".jpeg": imageJPEG, ".webp": imageWebP}

// Static preloads explicitly public assets. A request path never opens a file.
func Static(files fs.FS) ([]Endpoint, error) {
	var routes []Endpoint
	remaining := 8 << 20
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." && d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !fs.ValidPath(name) || d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("static: unsafe path %q", name)
		}
		if d.IsDir() {
			return nil
		}
		media := assetTypes[path.Ext(name)]
		if !jethttp.LiteralPath("/static/"+name) || media == 0 || !d.Type().IsRegular() || len(routes) >= 1024 {
			return fmt.Errorf("static: unsupported asset %q or too many files", name)
		}
		f, err := files.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, jethttp.MaxBody+1))
		if err != nil {
			return err
		}
		remaining -= len(data)
		if remaining < 0 || len(data) > jethttp.MaxBody || media < imagePNG && !utf8.Valid(data) {
			return fmt.Errorf("static: invalid encoding or size for %q", name)
		}
		routes = append(routes, Endpoint{Method: "GET", Path: "/static/" + name, Handle: func(context.Context, Input) Reply {
			return Reply{Status: 200, Body: data, media: media}
		}})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return routes, nil
}
