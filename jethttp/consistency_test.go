package jethttp

import (
	"fmt"
	"testing"
	"time"
)

type testSQLState string

func (e testSQLState) Error() string    { return "private database details" }
func (e testSQLState) SQLState() string { return string(e) }

func TestPublicStoreErrors(t *testing.T) {
	for state, want := range map[testSQLState]int{"23503": 409, "23505": 409, "23514": 422, "23502": 422, "unknown": 500} {
		got := storeError(fmt.Errorf("private data: %w", state))
		code := map[int]string{409: "conflict", 422: "validation_failed", 500: "internal_error"}[want]
		if got.Status != want || string(got.Body) != `{"error":"`+code+`"}` {
			t.Fatal(got)
		}
	}
}

func TestPredictionReservesDeviation(t *testing.T) {
	g, err := NewPredictiveLimit(1, 1, 10*time.Millisecond, 2, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	g.lastSample = now
	for range 8 {
		g.forecast.observe(4*time.Millisecond, false)
	}
	if got := g.waitBudget(t.Context(), now, now); got != 6*time.Millisecond {
		t.Fatal(got)
	}
	g.forecast.observe(12*time.Millisecond, false)
	if got := g.waitBudget(t.Context(), now, now); got != 4*time.Millisecond {
		t.Fatal(got)
	}
	g.forecast.observe(0, true)
	if got := g.waitBudget(t.Context(), now, now); got != 0 {
		t.Fatal(got)
	}
}
