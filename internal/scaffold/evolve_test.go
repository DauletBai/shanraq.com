package scaffold

import (
	"os"
	"strings"
	"testing"
)

func TestSchemaChanges(t *testing.T) {
	for _, bad := range []string{"x:enum(a,a)", "x:enum(a,b')", "x:ref(bad-name)", "x:many(tags)?", "x:uuid??", "x:float[]", "x:one()"} {
		if _, err := parse("books", []string{"title:string", bad}); err == nil {
			t.Fatal(bad)
		}
	}
	model := func(spec ...string) schema {
		s, err := parse("books", spec)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	old := model("title:string", "state:enum(a,b)")
	for _, next := range []schema{model("title:string"), model("title:string", "state:enum(a,c)"), model("title:uuid", "state:enum(a,b)"), model("title:string", "state:enum(a,b)", "x:money")} {
		if _, _, err := changes(old, next); err == nil {
			t.Fatalf("unsafe diff %v", next)
		}
	}
	next := model("title:string?", "state:enum(a,b)", "owner:ref(authors)?", "tags:many(tags)")
	up, down, err := changes(old, next)
	if err != nil || !strings.Contains(up, "DROP NOT NULL") || !strings.Contains(up, "CREATE INDEX") || !strings.HasPrefix(down, "DROP TABLE") || !strings.Contains(down, "SET NOT NULL") {
		t.Fatal(up, down, err)
	}
	if u, d, err := changes(next, next); err != nil || u != "" || d != "" {
		t.Fatal(u, d, err)
	}
}

func TestEvolutionPreservesEdits(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, d := range []string{"internal/books", "migrations"} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{"schema.json": `["title:string"]`, "resource.go": "// local edits"} {
		if err := os.WriteFile("internal/books/"+name, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Evolve("books", []string{"title:string", "price:money?"}); err == nil || !strings.Contains(err.Error(), "preserving edited") {
		t.Fatal(err)
	}
	if files, err := os.ReadDir("migrations"); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}
