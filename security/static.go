package security

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

// Static serves regular files from a trusted public tree such as embed.FS.
// A directly supplied embed.FS gets content-based ETags for revalidation.
// Mount it with http.StripPrefix. The supplied filesystem must confine access
// to published assets, including any symlinks.
func Static(files fs.FS) http.Handler {
	_, immutable := files.(embed.FS)
	var tags sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if !fs.ValidPath(name) || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") || strings.ContainsAny(name, "\\\x00") {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		useTag := immutable && h.Get("ETag") == "" && h.Get("Content-Encoding") == ""
		var tag string
		if useTag {
			// Only validated regular files from this exact embed.FS have
			// cached tags. An exact revalidation needs no file handle.
			if cached, ok := tags.Load(name); ok {
				tag = cached.(string)
				if respond.MatchesImmutable(r, tag) {
					h.Set("ETag", tag)
					protectSVG(h, name)
					respond.NotModified(w)
					return
				}
			}
		}
		f, err := files.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		content, ok := f.(io.ReadSeeker)
		if err != nil || !info.Mode().IsRegular() || !ok {
			http.NotFound(w, r)
			return
		}
		if useTag {
			if tag == "" {
				tag, err = embeddedTag(&tags, name, content)
				if err != nil {
					http.Error(w, "cannot read asset", http.StatusInternalServerError)
					return
				}
			}
			h.Set("ETag", tag)
		}
		protectSVG(h, name)
		http.ServeContent(w, r, name, info.ModTime(), content)
	})
}

// Animated SVGs need embedded styles. Keep scripts and external resources
// disabled on both full and revalidated responses.
func protectSVG(h http.Header, name string) {
	if strings.EqualFold(path.Ext(name), ".svg") && h.Get("Content-Security-Policy") == webpolicy.CSP {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; sandbox")
	}
}

// Only existing embedded files reach this cache. Retain neither the original
// request URL nor a second copy of the asset.
func embeddedTag(tags *sync.Map, name string, content io.ReadSeeker) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, content); err != nil {
		return "", err
	}
	if _, err := content.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	tag := fmt.Sprintf("\"%x\"", h.Sum(nil))
	tags.Store(strings.Clone(name), tag)
	return tag, nil
}
