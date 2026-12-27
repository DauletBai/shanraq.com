// Command apicheck compares the public packages in two Shanraq source trees.
// This separate tools module is never imported by the framework or CLI.
package main

import (
	"fmt"
	"go/types"
	"log"
	"os"
	"slices"
	"strings"

	"golang.org/x/exp/apidiff"
	"golang.org/x/tools/go/packages"
)

type library map[string]*types.Package

// apidiff compares imported named types by package path and name. Compare
// the defining packages too: e.g. JetHTTP's Input.Clone lives in internal/jethttp/tcp.
func (lib library) aliasSources() library {
	sources := library{}
	for _, p := range lib {
		for _, name := range p.Scope().Names() {
			obj, ok := p.Scope().Lookup(name).(*types.TypeName)
			if !ok || !obj.Exported() || !obj.IsAlias() {
				continue
			}
			named, ok := types.Unalias(obj.Type()).(*types.Named)
			if !ok {
				continue
			}
			if source := named.Obj().Pkg(); source != nil && strings.HasPrefix(source.Path(), "shanraq.com/internal/") {
				sources[source.Path()] = source
			}
		}
	}
	return sources
}

func load(dir string) library {
	pkgs, err := packages.Load(&packages.Config{Dir: dir, Mode: packages.LoadTypes}, "./...")
	if err != nil {
		log.Fatal(err)
	}
	if packages.PrintErrors(pkgs) != 0 {
		log.Fatalf("cannot load packages in %s", dir)
	}
	out := library{}
	for _, p := range pkgs {
		if p.Name == "main" || strings.Contains(p.PkgPath+"/", "/internal/") ||
			strings.HasPrefix(p.PkgPath, "shanraq.com/examples/") ||
			strings.HasPrefix(p.PkgPath, "shanraq.com/cmd/") {
			continue
		}
		out[p.PkgPath] = p.Types
	}
	if out["shanraq.com"] == nil {
		log.Fatalf("missing root package in %s", dir)
	}
	return out
}

func incompatible(old, current library) []string {
	var changes []string
	for name, before := range old {
		after := current[name]
		if after == nil {
			changes = append(changes, name+": package removed")
			continue
		}
		if before.Name() != after.Name() {
			changes = append(changes, name+": package renamed to "+after.Name())
		}
		for _, c := range apidiff.Changes(before, after).Changes {
			if !c.Compatible {
				changes = append(changes, name+": "+c.Message)
			}
		}
	}
	slices.Sort(changes)
	return changes
}

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: apicheck BASE_DIRECTORY CANDIDATE_DIRECTORY")
	}
	old, current := load(os.Args[1]), load(os.Args[2])
	public := incompatible(old, current)
	sources := old.aliasSources()
	internal := incompatible(sources, current.aliasSources())
	fmt.Printf("Public packages: %d → %d, incompatible changes: %d\n", len(old), len(current), len(public))
	fmt.Printf("Internal packages defining public aliases: %d, incompatible changes: %d\n", len(sources), len(internal))
	for _, c := range append(public, internal...) {
		fmt.Println(c)
	}
	if len(public)+len(internal) != 0 {
		os.Exit(1)
	}
}
