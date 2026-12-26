package jethttp

import (
	"context"
	"strconv"
	"testing"
)

type benchmarkRow struct{ ID int64 }

func (benchmarkRow) ShanraqJSONEncoder() func([]byte, benchmarkRow) ([]byte, error) {
	return appendBenchmarkRow
}

func appendBenchmarkRow(dst []byte, row benchmarkRow) ([]byte, error) {
	dst = append(dst, `{"id":`...)
	dst = strconv.AppendInt(dst, row.ID, 10)
	return append(dst, '}'), nil
}

func (benchmarkRow) ShanraqStaticJSONEncoder() func([]byte, benchmarkRow) ([]byte, error) {
	return appendBenchmarkRow
}

type perRow int64

func (r *perRow) ShanraqJSONEncoder() func([]byte, perRow) ([]byte, error) {
	return func(dst []byte, _ perRow) ([]byte, error) { return strconv.AppendInt(dst, int64(*r), 10), nil }
}

func TestRowResponder(t *testing.T) {
	respond := rowResponder[benchmarkRow]()
	row := benchmarkRow{ID: 7}
	if r := respond(201, row, nil); r.Status != 201 || string(r.Body) != `{"id":7}` {
		t.Fatal(r)
	}
	if r := respond(200, row, context.Canceled); r.Status != 503 {
		t.Fatal(r)
	}
	legacy := rowResponder[perRow]()
	for _, v := range []perRow{3, 5} {
		if got := legacy(200, v, nil); string(got.Body) != strconv.Itoa(int(v)) {
			t.Fatal(got)
		}
	}
}

func BenchmarkStoredEncoder(b *testing.B) {
	row := benchmarkRow{ID: 7}
	respond := rowResponder[benchmarkRow]()
	for _, tc := range []struct {
		name   string
		encode func(benchmarkRow) Reply
	}{
		{"direct", func(r benchmarkRow) Reply {
			body, _ := appendBenchmarkRow(nil, r)
			return Reply{Status: 200, Body: body}
		}},
		{"registered", func(r benchmarkRow) Reply { return respond(200, r, nil) }},
		{"stored", func(r benchmarkRow) Reply { return stored(200, r, nil) }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				res := tc.encode(row)
				if res.Status != 200 || string(res.Body) != `{"id":7}` {
					b.Fatal(res)
				}
			}
		})
	}
}
