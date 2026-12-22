package respond

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type Input struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
	Amount int64  `json:"price_tiyn"`
}

type model struct {
	ID uint64 `json:"id"`
	Input
}

type special model

func (*special) MarshalJSON() ([]byte, error) { return []byte(`"custom"`), nil }

type masked string

func (masked) MarshalText() ([]byte, error) { return []byte("redacted"), nil }

type collection []model

func (collection) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

func compare[T any](t *testing.T, fast bool, values ...T) {
	t.Helper()
	if got := recordPlan(reflect.TypeFor[T]()) != nil; got != fast {
		t.Fatalf("unexpected encoder for %v", reflect.TypeFor[T]())
	}
	var current T
	h := JSON(201, func(*http.Request) (T, error) { return current, nil }, func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "failed", 500)
	})
	for _, current = range values {
		want, err := json.Marshal(current)
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", "/", nil))
		if err != nil {
			if w.Code != 500 || w.Body.String() != "failed\n" {
				t.Fatal("partial response on encoding failure")
			}
			continue
		}
		if w.Code != 201 || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Body.String() != string(want) {
			t.Fatalf("%T: got %d %.120q, want %.120q", current, w.Code, w.Body.String(), want)
		}
	}
}

func TestRecordWireFormat(t *testing.T) {
	m := model{math.MaxUint64, Input{"\x00\t\r\n\\\"<&>\u2028\u2029 Алматы 🫖", true, math.MinInt64}}
	bad := model{Input: Input{Name: "bad\xff"}}
	large := model{Input: Input{Name: strings.Repeat("x", maxBufferCap+1)}}
	compare(t, true, m, large, bad, m, model{}, m)
	compare(t, true, &m, nil, &bad, &large, &m)
	compare(t, true, []model(nil), []model{}, []model{m, m}, []model{m, bad}, []model{m, large}, []model{m})
	compare(t, true, make([]model, 2048))
	compare(t, true, struct {
		A int8   `json:"a"`
		B int16  `json:"b"`
		C int32  `json:"c"`
		D int    `json:"d"`
		E uint8  `json:"e"`
		F uint16 `json:"f"`
		G uint32 `json:"g"`
		H uint   `json:"h"`
	}{-1, -2, -3, -4, 5, 6, 7, 8})
}

func TestFallback(t *testing.T) {
	compare(t, false, special{})
	compare(t, false, collection{})
	compare(t, false, struct {
		Secret masked `json:"secret"`
	}{"private"})
	compare(t, false, struct {
		Secret string `json:"-"`
	}{"private"})
	compare(t, false, struct {
		A int `json:"a,string"`
	}{42})
	compare(t, false, struct {
		A bool `json:"a,omitzero"`
	}{})
	compare(t, false, struct{ Name string }{"value"})
	compare(t, false, struct {
		X float64 `json:"x"`
	}{math.Inf(1)})
	compare(t, false, struct {
		X int `json:"x-y"`
	}{3})
	compare(t, false, struct {
		Input
		Name string `json:"name"`
	}{Input{"old", true, 1}, "new"})
	compare(t, false, struct{ *Input }{})
	compare(t, false, struct {
		Data []byte `json:"data"`
	}{[]byte("test")})
}

func TestRecordErrorsAndIsolation(t *testing.T) {
	h := JSON(200, func(r *http.Request) (model, error) {
		name := r.Header.Get("Name")
		if name == "" {
			return model{}, errors.New("missing name")
		}
		return model{Input: Input{Name: name}}, nil
	}, func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(422) })
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			for j := range 20 {
				name := strings.Repeat(string(rune('a'+i)), 1+j)
				if j == 0 {
					name = ""
				}
				if j == 7 {
					name = strings.Repeat(name, 9000)
				}
				r := httptest.NewRequest("GET", "/", nil)
				r.Header.Set("Name", name)
				w := httptest.NewRecorder()
				h(w, r)
				if j == 0 {
					if w.Code != 422 || w.Body.Len() != 0 {
						t.Error("endpoint error lost")
					}
					continue
				}
				want, _ := json.Marshal(model{Input: Input{Name: name}})
				if w.Code != 200 || w.Body.String() != string(want) {
					t.Error("response mismatch")
				}
				w.Header()["Content-Type"][0] = "changed"
			}
		})
	}
	wg.Wait()
}

func FuzzRecord(f *testing.F) {
	f.Add("quote \" and \\", int64(-42), uint64(15), true)
	f.Add("invalid\xff", int64(0), uint64(0), false)
	f.Fuzz(func(t *testing.T, s string, n int64, id uint64, active bool) {
		m := model{id, Input{s, active, n}}
		compare(t, true, m)
		compare(t, true, []model{{}, m})
	})
}

func TestQuoteField(t *testing.T) {
	cases := []string{"", "Алматы", strings.Repeat("x", 32), strings.Repeat("x", 33)}
	for i := range 256 {
		cases = append(cases, "a"+string([]byte{byte(i)})+"z")
	}
	for _, text := range cases {
		want, err := jsontext.AppendQuote([]byte{'['}, text)
		for _, capacity := range []int{1, len(text) + 3, 80} {
			buf := make([]byte, 1, capacity)
			buf[0] = '['
			got, gotErr := quoteField(buf, text)
			if (err == nil) != (gotErr == nil) || string(got) != string(want) {
				t.Fatalf("quote %q: %q %v, want %q %v", text, got, gotErr, want, err)
			}
		}
	}
}

// Hit every lane of a word, both ends of a long block and the scalar tail.
func TestLongQuoteField(t *testing.T) {
	for _, size := range []int{63, 64, 65, 71, 128, 135} {
		buf := make([]byte, 1, size+8)
		buf[0] = '['
		for i := 0; i < size; i++ {
			for c := range 256 {
				text := strings.Repeat("x", i) + string([]byte{byte(c)}) + strings.Repeat(" ", size-i-1)
				want, err := jsontext.AppendQuote([]byte{'['}, text)
				got, gotErr := quoteField(buf, text)
				if (err == nil) != (gotErr == nil) || string(got) != string(want) {
					t.Fatalf("size %d byte %x at %d: %q %v, want %q %v", size, c, i, got, gotErr, want, err)
				}
			}
		}
	}
}

func BenchmarkQuoteField(b *testing.B) {
	for _, tc := range []struct{ name, text string }{
		{"Short", "Mint tea"},
		{"ASCII64K", strings.Repeat("Go data ", 8191)},
		{"Unicode", strings.Repeat("Сәлем ", 1024)},
		{"Escaped", strings.Repeat("line\n", 4096)},
		{"LateQuote", strings.Repeat("a", 16383) + "\""},
	} {
		b.Run(tc.name, func(b *testing.B) {
			want, err := jsontext.AppendQuote(nil, tc.text)
			buf := make([]byte, 0, len(want))
			got, gotErr := quoteField(buf, tc.text)
			if err != nil || gotErr != nil || string(got) != string(want) {
				b.Fatal("unexpected JSON string")
			}
			b.ReportAllocs()
			for b.Loop() {
				quoteField(buf, tc.text)
			}
		})
	}
}

func FuzzLongQuote(f *testing.F) {
	for _, suffix := range []string{"", "\x00", "é\\end", "abc\"\n", "😀\x80", "𐐷\u2028字", strings.Repeat("\n", 128)} {
		f.Add(uint8(63), suffix)
	}
	f.Fuzz(func(t *testing.T, n uint8, suffix string) {
		text := strings.Repeat("x", int(n)+1) + suffix
		want, err := jsontext.AppendQuote([]byte("prefix:"), text)
		dst := make([]byte, 7, len(text)+9)
		copy(dst, "prefix:")
		got, gotErr := quoteField(dst, text)
		if (err == nil) != (gotErr == nil) || string(got) != string(want) {
			t.Fatalf("got %q %v, want %q %v", got, gotErr, want, err)
		}
	})
}

func TestConcurrentRecordRegistration(t *testing.T) {
	type product struct {
		Code  string `json:"code"`
		Price int64  `json:"price"`
	}
	value := product{"A", 10}
	types := []reflect.Type{reflect.TypeFor[product](), reflect.TypeFor[[]product](), reflect.TypeFor[*product]()}
	plans := make([]*plan, 60)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range plans {
		wg.Go(func() {
			<-start
			plans[i] = recordPlan(types[i%len(types)])
		})
	}
	close(start)
	wg.Wait()
	for i, p := range plans {
		if p == nil || p.shape != types[i%len(types)].Kind() || len(p.fields) != 2 || &p.fields[0] != &plans[0].fields[0] {
			t.Fatalf("unexpected plan at %d: %+v", i, p)
		}
	}
	compare(t, true, value)
	compare(t, true, &value, nil)
	compare(t, true, []product{value, value}, nil)
	// A custom collection encoder must take precedence over a cached model.
	compare(t, true, model{})
	compare(t, false, collection{})
}

func TestListReservation(t *testing.T) {
	type row struct {
		Name string `json:"name"`
		OK   bool   `json:"ok"`
		N    int    `json:"n"`
	}
	input := []row{{OK: true}}
	v := reflect.ValueOf(input)
	want, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // both initial and cached registration
		p := recordPlan(v.Type())
		if p.minRecord != len(want)-2 {
			t.Fatalf("incorrect minimum record size %d", p.minRecord)
		}
		dst := make([]byte, maxBufferCap-len(want), maxBufferCap)
		got := p.appendValue(dst, v)
		if len(got) != maxBufferCap || string(got[len(dst):]) != string(want) {
			t.Fatal("rejected exact fit")
		}
		if p.appendValue(dst[:len(dst)+1], v) != nil {
			t.Fatal("reserved beyond the buffer limit")
		}
	}
	// Lists that cannot fit still serialize through the standard fallback.
	compare(t, true, make([]row, maxBufferCap/(len(want)-1)+1))
}

// Exercise both a newly borrowed small buffer and one sized by a prior response.
func BenchmarkRecordList(b *testing.B) {
	items := make([]model, 128)
	for i := range items {
		items[i] = model{uint64(i), Input{"Tea", true, 1200}}
	}
	v := reflect.ValueOf(items)
	p := recordPlan(v.Type())
	want, err := json.Marshal(items)
	if err != nil || !reflect.DeepEqual(p.appendValue(nil, v), want) {
		b.Fatal("unexpected record list")
	}
	for _, size := range []int{256, len(want)} {
		name := "cold"
		if size == len(want) {
			name = "warm"
		}
		b.Run(name, func(b *testing.B) {
			dst := make([]byte, 0, size)
			b.ReportAllocs()
			for b.Loop() {
				if len(p.appendValue(dst, v)) != len(want) {
					b.Fatal("wrong length")
				}
			}
		})
	}
}

func TestTextRecords(t *testing.T) {
	type label struct {
		Name string `json:"text"`
	}
	compare(t, true, []label(nil), []label{}, []label{{""}, {"a"}, {"a\n\t\\\""}, {"Қазақстан"}, {"<>&"}}, []label{{"first"}, {"bad\xff"}}, []label{{strings.Repeat("a", maxBufferCap)}})
	type Label struct {
		Text string `json:"value"`
	}
	type wrapped struct{ Label }
	compare(t, true, []wrapped{{Label{"nested"}}})
}
