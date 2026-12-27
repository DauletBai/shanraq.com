package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func fixture(t *testing.T, src string) library {
	t.Helper()
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "api.go", "package example\n"+src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("example", fs, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return library{"example": pkg}
}

func TestCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		breaks              bool
	}{
		{"remove", "func New() {}", "", true},
		{"signature", "func HTML(t *int) {}", "func HTML(t *string) {}", true},
		{"alias field", "type input struct{ Path string }; type Input = input", "type input struct{}; type Input = input", true},
		{"method", "type Input struct{}; func (*Input) Clone() {}", "type Input struct{}", true},
		{"implementation", "func Run(n int) {}", "func Run(limit int) { println(limit) }; func New() {}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := incompatible(fixture(t, tc.before), fixture(t, tc.after)); (len(got) != 0) != tc.breaks {
				t.Fatalf("unexpected changes: %v", got)
			}
		})
	}
	if len(incompatible(fixture(t, ""), library{})) == 0 {
		t.Fatal("missing package passed")
	}
}

func TestAliasSources(t *testing.T) {
	transport := types.NewPackage("shanraq.com/internal/jethttp/tcp", "tcp")
	input := types.NewTypeName(token.NoPos, transport, "Input", nil)
	types.NewNamed(input, types.NewStruct(nil, nil), nil)
	transport.Scope().Insert(input)
	lib := fixture(t, "")
	pkg := lib["example"]
	alias := types.NewTypeName(token.NoPos, pkg, "Input", nil)
	types.NewAlias(alias, input.Type())
	pkg.Scope().Insert(alias)
	if got := lib.aliasSources(); len(got) != 1 || got[transport.Path()] != transport {
		t.Fatalf("missing alias source: %v", got)
	}
}
