package main

import (
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestPublishedCRUDTables(t *testing.T) {
	w := web.NewResponse("test")
	benchmarkSite(t.Context())(w, testRequest("GET", "/benchmarks", nil))
	page := w.Body.String()
	if w.Code != 200 || !strings.Contains(page, "/tree/08f0b65241a93133391367809fb3c207153af16c/docs/benchmarks/jethttp-20261222") {
		t.Fatal("missing pinned data source")
	}
	tables := strings.Split(page, `<table class="docker-grid">`)
	if len(tables) != 3 {
		t.Fatalf("expected two tables, got %d", len(tables)-1)
	}
	for i, first := range []string{"387,041", "60,551"} {
		table, _, ok := strings.Cut(tables[i+1], "</table>")
		rows := strings.Split(table, `<th scope="row">`)
		if !ok || len(rows) != 11 || !strings.Contains(rows[1], first+" ops/s") {
			t.Errorf("unexpected results for table %d", i)
			continue
		}
		for _, row := range rows[1:] {
			if strings.Count(row, "</td>") != 5 {
				t.Errorf("missing metric in table %d", i)
			}
		}
	}
}
