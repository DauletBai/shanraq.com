package rate

import (
	"testing"
	"time"
)

func TestVariation(t *testing.T) {
	// Two clients, with a large discontinuity between their sample slices.
	s := []time.Duration{5, 8, 1000, 995, 999}
	if sum, n := Variation(s, 2); sum != 12 || n != 3 {
		t.Fatal(sum, n)
	}
	if sum, n := Variation(s, 1); sum != 1004 || n != 4 {
		t.Fatal(sum, n)
	}
	if sum, n := Variation(s, 0); sum != 0 || n != 0 {
		t.Fatal(sum, n)
	}
}
