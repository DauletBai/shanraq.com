package jettmpl

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

type traceRow struct {
	A, B, C string
}

type traceData struct {
	Rows []traceRow
}

func TestTraceLifetime(t *testing.T) {
	page, err := CompileHTML[traceData]("{{range .Rows}}{{.A}}{{.B}}{{.C}}{{end}}")
	if err != nil {
		t.Fatal(err)
	}
	// Leave exactly one slot. Exercise both replay and overflow on it.
	for i := 1; i < len(traces); i++ {
		slot := borrowTrace()
		if slot == nil {
			t.Fatal("unexpected busy trace")
		}
		defer slot.release()
	}
	takeCleanSlot := func() *traceSlot {
		t.Helper()
		slot := borrowTrace()
		if slot == nil {
			t.Fatal("trace not released")
		}
		if slot.out != nil || slot.values != [1024]string{} {
			slot.release()
			t.Fatal("retained render data")
		}
		return slot
	}
	for _, n := range []int{33, 128, 129, 512} {
		data := traceData{Rows: make([]traceRow, n)}
		for i := range data.Rows {
			data.Rows[i] = traceRow{"a", "<", "b"}
		}
		want := strings.Repeat("a&lt;b", n)
		dst := make([]byte, len(want))
		got, err := page.RenderInto(dst, data)
		if err != nil || string(got) != want || &dst[0] != &got[0] {
			t.Fatal(n, err)
		}
		takeCleanSlot().release()
		data.Rows[n-1].C = "\xff"
		before := bytes.Repeat([]byte{'?'}, len(dst))
		copy(dst, before)
		if got, err := page.RenderInto(dst, data); err == nil || got != nil || !bytes.Equal(dst, before) {
			t.Fatal("late error changed destination")
		}
		data.Rows[n-1].C = "b"
		slot := takeCleanSlot()
		// No slots available. The local fallback must still produce the same bytes.
		got, err = page.RenderInto(dst, data)
		slot.release()
		if err != nil || string(got) != want {
			t.Fatal(n, err)
		}
	}
}

func TestConcurrentTraces(t *testing.T) {
	page, err := CompileHTML[traceData](`{{range .Rows}}<a href="{{.A}}">{{.B}}{{.B}}</a>{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for worker := range 2 * len(traces) {
		wg.Go(func() {
			name := fmt.Sprint(worker)
			data := traceData{Rows: make([]traceRow, 33+worker*17)}
			for i := range data.Rows {
				data.Rows[i] = traceRow{A: "/a?x&y", B: name}
			}
			want := strings.Repeat(`<a href="/a?x&amp;y">`+name+name+"</a>", len(data.Rows))
			dst := make([]byte, len(want))
			for range 40 {
				got, err := page.RenderInto(dst, data)
				if err != nil || string(got) != want {
					t.Errorf("worker %d received a different page (%v)", worker, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func FuzzLinkMeasurement(f *testing.F) {
	for _, s := range []string{"/", "//host", "/a b", "/a ", "/\t", "/a\\b", "/a%20b", "/?#<>&", "/Кітап", "/\xff", "javascript:alert(1)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 65536 {
			return
		}
		v, n := measureSlot(s, true)
		if !utf8.ValidString(s) {
			if n >= 0 {
				t.Fatal("accepted invalid encoding")
			}
			return
		}
		want := s
		if !allowedLink(s) {
			want = "#ZgotmplZ"
		}
		if v != want || n != len(appendLink(nil, want)) {
			t.Fatalf("link policy or encoded size differs: %q, length %d", v, n)
		}
	})
}

// Three independent values per row fit 341 times. Repeated text shares
// the previous value, and links keep their own escaping policy.
func TestUnrecordedRows(t *testing.T) {
	page, err := CompileHTML[traceData](`{{range .Rows}}<a href="{{.A}}">{{.B}}{{.B}}{{.C}}</a>{{end}}`)
	if err != nil || page.traceRows != 341 {
		t.Fatalf("unexpected trace limit: %v (%v)", page, err)
	}
	for range traces {
		slot := borrowTrace()
		if slot == nil {
			t.Fatal("unexpected busy trace")
		}
		defer slot.release()
	}
	for _, n := range []int{341, 342, 512} {
		data := traceData{Rows: make([]traceRow, n)}
		for i := range data.Rows {
			data.Rows[i] = traceRow{"javascript:bad", "<", "&"}
		}
		want := strings.Repeat(`<a href="#ZgotmplZ">&lt;&lt;&amp;</a>`, n)
		dst := make([]byte, len(want))
		render := func() {
			body, err := page.RenderInto(dst, data)
			if err != nil || len(body) != len(dst) || &body[0] != &dst[0] {
				t.Fatalf("unexpected render for %d rows: %v", n, err)
			}
		}
		if allocs := testing.AllocsPerRun(10, render); allocs != 0 || string(dst) != want {
			t.Fatalf("%d rows: incorrect output or %.1f allocations", n, allocs)
		}
		data.Rows[n-1].C = "\xff"
		if got, err := page.RenderInto(dst, data); err == nil || got != nil || string(dst) != want {
			t.Fatal("late error changed destination", n)
		}
	}
}

func BenchmarkSaturatedTrace(b *testing.B) {
	page, err := CompileHTML[traceData]("{{range .Rows}}<p>{{.A}}{{.B}}{{.C}}</p>{{end}}")
	if err != nil {
		b.Fatal(err)
	}
	for range traces {
		slot := borrowTrace()
		if slot == nil {
			b.Fatal("unexpected busy trace")
		}
		defer slot.release()
	}
	for _, n := range []int{128, 341, 342, 480, 512} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			data := traceData{Rows: make([]traceRow, n)}
			for i := range data.Rows {
				data.Rows[i] = traceRow{"item", "a&", "b"}
			}
			want := strings.Repeat("<p>itema&amp;b</p>", n)
			dst := make([]byte, len(want))
			if got, err := page.RenderInto(dst, data); err != nil || string(got) != want {
				b.Fatal("invalid saturated output", err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := page.RenderInto(dst, data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
