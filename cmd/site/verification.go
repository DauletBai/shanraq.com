package main

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"shanraq.com/jethttp/web"
)

// Only serve the three exact proof paths. The operator supplies the IDs
// outside the source tree. Never expose the directory or its other files.
func registerVerification(mux *web.Routes, dir fs.FS) error {
	for _, spec := range []struct{ file, pattern, path, kind, content string }{
		{"bing", "^[0-9A-Fa-f]{32}$", "/BingSiteAuth.xml", "application/xml",
			"<?xml version=\"1.0\"?>\n<users>\n\t<user>{id}</user>\n</users>"},
		{"yandex", "^[0-9a-f]{16}$", "/yandex_{id}.html", "text/html",
			"<html>\n    <head>\n        <meta http-equiv=\"Content-Type\" content=\"text/html; charset=UTF-8\">\n    </head>\n    <body>Verification: {id}</body>\n</html>"},
		{"indexnow", "^[0-9a-f]{32}$", "/{id}.txt", "text/plain", "{id}"},
	} {
		raw, err := fs.ReadFile(dir, spec.file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("search verification: %w", err)
		}
		id := strings.TrimSpace(string(raw))
		if !regexp.MustCompile(spec.pattern).MatchString(id) {
			return fmt.Errorf("invalid %s verification ID", spec.file)
		}
		expand := func(s string) string { return strings.ReplaceAll(s, "{id}", id) }
		proof := web.Asset(spec.kind+"; charset=utf-8", []byte(expand(spec.content)))
		mux.Handle("GET "+expand(spec.path), func(w *web.Response, r *web.Request) {
			w.Header().Set("X-Robots-Tag", "noindex")
			proof(w, r)
		})
	}
	return nil
}
