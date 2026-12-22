//go:build shanraq_perf && shanraq_jethttp

package shanraq

import (
	"context"
	"testing"

	"shanraq.com/internal/jetbench"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
)

func BenchmarkJetTransitionTCP(b *testing.B) {
	transitionTCP(b, func() (testListener, error) {
		r := respond.NewLookup("/items/{id}", func(_ context.Context, id string) (string, error) { return id, nil }, WriteError)
		r.Bounded = true
		return jetbench.New([]respond.Lookup{*r}, "example.test", observe.New(observe.Options{}))
	})
}
