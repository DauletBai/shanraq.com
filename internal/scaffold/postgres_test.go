package scaffold

import (
	"fmt"
	"strings"
	"testing"
)

func TestBatchQueries(t *testing.T) {
	for _, width := range []int{1, 4, 128} {
		fields := []string{"pos:int64"}
		for i := 1; i < width; i++ {
			fields = append(fields, fmt.Sprintf("col%d:bool", i))
		}
		model, err := parse("items", fields)
		if err != nil {
			t.Fatal(err)
		}
		data, err := render("postgres.go", model)
		if err != nil {
			t.Fatal(err)
		}
		code := string(data)
		for _, want := range []string{
			"GetMany(", "InsertBatch(", "UpdateMany(", "DeleteMany(",
			`SELECT t."id",t."pos"`, "ORDER BY wanted.pos",
			fmt.Sprintf("WHERE id=ANY($%d::text::bigint[])", width+1),
			"WHERE id=ANY($1::text::bigint[])",
		} {
			if !strings.Contains(code, want) {
				t.Fatalf("width %d missing %q", width, want)
			}
		}
	}
}
