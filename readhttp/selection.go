//go:build !shanraq_perf || !shanraq_index_control

package readhttp

import (
	"net/http"

	"shanraq.com/internal/respond"
)

// A general mux may contain host and HEAD overrides, including routes
// registered directly on the embedded ServeMux.
type routeSelection struct{}
type probeBudget struct{}

func (f *fallback) allowRefresh(*requestStream) bool { return false }

func (*requestStream) refresh(*http.Request) bool { return false }

func (f *fallback) matchNative(r *http.Request) respond.LookupMatch {
	return (respond.LookupMux{ServeMux: f.routes}).Match(r)
}
