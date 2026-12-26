package scaffold

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

const source = "// Shanraq resource\npackage products\ntype Model struct { ID int64 `json:\"id\"`; Input }\ntype Input struct { Name string `json:\"name\"` }\n"

func TestRejectUnsupportedSchema(t *testing.T) {
	for _, change := range [][2]string{
		{"products", "something"}, {"// Shanraq resource", ""}, {"ID int64", "ID int"}, {"; Input", "; *Input"},
		{"; Input", "; Input; Extra bool"}, {"Name string", "Other string"}, {"Name string", "Name []byte"},
		{"Name string", "Name float64"}, {"Name string", "Name, Other string"}, {"Name string", "Name"},
		{`"name"`, `"-"`}, {`"name"`, `"name,omitempty"`}, {`"name"`, `"name" db:"name"`},
		{"type Input struct", "type Input = struct"}, {"type Input struct", "type Input[T any] struct"},
	} {
		if _, err := jsonSchema("products", []byte(strings.Replace(source, change[0], change[1], 1))); err == nil {
			t.Errorf("accepted change %q", change)
		}
	}
}

func TestRegenerateJSON(t *testing.T) {
	t.Chdir(t.TempDir())
	const dir = "internal/products/"
	const dest = dir + "json_gen.go"
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(part string) {
		t.Helper()
		data, err := os.ReadFile(dest)
		if err != nil || !bytes.Contains(data, []byte(part)) {
			t.Fatalf("missing %q: %v", part, err)
		}
	}
	write(dir+"resource.go", source)
	if err := JSON("products"); err != nil {
		t.Fatal(err)
	}
	check("m.Input.Name")
	check("func (Model) ShanraqStaticJSONEncoder()")
	check("func (Model) ShanraqJSONEncoder()")
	write(dir+"resource.go", strings.NewReplacer("Name string", "Active bool", `"name"`, `"active"`).Replace(source))
	if err := JSON("products"); err != nil {
		t.Fatal(err)
	}
	check("m.Input.Active")
	write(dir+"resource.go", strings.ReplaceAll(source, `"name"`, `"-"`))
	if JSON("products") == nil {
		t.Fatal("accepted hidden field")
	}
	check("m.Input.Active")
	write(dir+"resource.go", source)
	write(dest, "// custom")
	if JSON("products") == nil || JSON("../products") == nil {
		t.Fatal("accepted unsafe destination")
	}
	check("// custom")
	if err := os.Rename(dest, "custom"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../custom", dest); err != nil {
		t.Skip(err)
	}
	if JSON("products") == nil {
		t.Fatal("overwrote symlink")
	}
	check("// custom")
}
