package respond

import "net/http"

// MatchesImmutable is only for GET and HEAD with a generated strong tag
// and no modification time. Leave lists, wildcards, weak tags and other
// preconditions to ServeContent, especially the higher-priority If-Match.
func MatchesImmutable(r *http.Request, tag string) bool {
	match := r.Header["If-None-Match"]
	return len(match) == 1 && match[0] == tag && len(r.Header["If-Match"]) == 0 &&
		len(r.Header["If-Unmodified-Since"]) == 0 && len(r.Header["If-Modified-Since"]) == 0
}

// NotModified mirrors ServeContent for a response with an ETag.
func NotModified(w http.ResponseWriter) {
	h := w.Header()
	delete(h, "Content-Type")
	delete(h, "Content-Length")
	delete(h, "Content-Encoding")
	delete(h, "Last-Modified")
	w.WriteHeader(http.StatusNotModified)
}
