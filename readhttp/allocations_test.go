//go:build alloccheck && !race

package readhttp

import (
	"bufio"
	"strings"
	"testing"
)

func TestHeaderAllocationBudget(t *testing.T) {
	h := learned(t)
	var src strings.Reader
	br := bufio.NewReader(&src)
	got := testing.AllocsPerRun(1000, func() {
		src.Reset("GET /items/42 HTTP/1.1\r\n" + publicHeaders)
		br.Reset(&src)
		r, err := h.read(br)
		if err != nil || !allowed(r) {
			t.Fatalf("unexpected request: %v", err)
		}
	})
	if got > 5 {
		t.Fatalf("got %.2f allocations per repeated header block, budget 5", got)
	}
}
