package shop

import (
	"strings"
	"testing"
)

func TestProductID(t *testing.T) {
	for key, want := range map[string]int{
		"1": 1, "123-assam-100-g": 123, "9-" + strings.Repeat("a", 64): 9,
		"": 0, "0": 0, "01": 0, "-2": 0, "1-tea/2": 0, "1-": 0, "1-a--b": 0,
		"2147483648": 0, "1-" + strings.Repeat("a", 65): 0,
	} {
		if got := ProductID(key); got != want {
			t.Errorf("ProductID(%q) = %d, want %d", key, got, want)
		}
	}
}
