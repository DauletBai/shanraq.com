package shanraq

import (
	"net/http"
	"slices"
)

// Registrar is the part of a ServeMux used by Shanraq route packages.
type Registrar interface {
	Handle(string, http.Handler)
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

// Mux records explicit patterns during startup. Its zero value is ready to
// use. Finish registration before reading Patterns or serving requests.
type Mux struct {
	http.ServeMux
	patterns []string
}

func (m *Mux) Handle(pattern string, h http.Handler) {
	m.ServeMux.Handle(pattern, h)
	m.patterns = append(m.patterns, pattern)
}

func (m *Mux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.ServeMux.HandleFunc(pattern, h)
	m.patterns = append(m.patterns, pattern)
}

// Patterns returns a sorted snapshot. GET also serves HEAD as in net/http.
func (m *Mux) Patterns() []string {
	patterns := slices.Clone(m.patterns)
	slices.Sort(patterns)
	return patterns
}
