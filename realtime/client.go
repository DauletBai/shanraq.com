package realtime

import (
	_ "embed"
	"net/http"
)

//go:embed client.js
var client []byte

// Client serves the optional browser ES module for both transports.
func Client() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(client)
	})
}
