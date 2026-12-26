package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJetProject(t *testing.T) {
	for _, kind := range []string{"web", "api"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "library")
			t.Setenv("GOPROXY", "off")
			t.Setenv("GOWORK", "off")
			args := []string{"new", dir, "example.org/library"}
			if kind == "api" {
				args = []string{"new", dir, "--template", "api"}
			}
			if err := run(args); err != nil {
				t.Fatal(err)
			}
			t.Chdir(dir)
			if kind == "web" {
				if err := run([]string{"page", "book-list"}); err != nil {
					t.Fatal(err)
				}
			}
			for _, args := range [][]string{
				{"resource", "books", "title:string", "active:bool", "pages:int64"},
				{"resource", "counts", "n:int64"},
				{"json", "books"},
				{"resource", "reviews", "book_id:ref(books)", "state:enum(draft,live)", "tags:string[]", "extra:jsonb?"},
				{"admin", "reviews"},
				{"evolve", "reviews", "book_id:ref(books)", "state:enum(draft,live)", "tags:string[]", "extra:jsonb?", "posted:datetime?", "similar:many(books)"},
				{"json", "reviews"},
				{"wire"},
				{"check"},
			} {
				if err := run(args); err != nil {
					t.Fatal(args, err)
				}
			}
			out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			for _, dep := range strings.Fields(string(out)) {
				if dep == "net/http" {
					t.Fatalf("unexpected dependency %s", dep)
				}
			}

			cmd := exec.Command("go", "run", ".", "-routes")
			cmd.Env = append(cmd.Environ(), "APP_ENV=production", "HTTP_ALLOWED_HOSTS=books.test")
			b, err := cmd.CombinedOutput()
			if err != nil || strings.Contains(string(b), "/api/books") || !strings.Contains(string(b), "GET /readyz") {
				t.Fatalf("production routes %v: %s", err, b)
			}
			if kind == "web" && (!strings.Contains(string(b), "GET /book-list") || !strings.Contains(string(b), "GET /static/theme.css")) {
				t.Fatalf("missing web routes: %s", b)
			}
		})
	}
}
