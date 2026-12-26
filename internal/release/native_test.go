package main

import (
	"archive/zip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestNativeKit runs only in a clean checkout with the host Go toolchain.
func TestNativeKit(t *testing.T) {
	if os.Getenv("SHANRAQ_NATIVE_KIT") != "1" {
		t.Skip("set SHANRAQ_NATIVE_KIT=1 to build a host kit")
	}
	t.Chdir("../..")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	root := t.TempDir()
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if want := os.Getenv("EXPECTED_PLATFORM"); want != "" && want != platform {
		t.Fatalf("runner is %s, expected %s", platform, want)
	}
	tag := os.Getenv("RELEASE_VERSION")
	if err := build(tag, root, []string{platform}); err != nil {
		t.Fatal(err)
	}
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimSpace(string(head))
	if tag == "" {
		tag = "dev-" + commit[:12]
	}
	file := fmt.Sprintf("shanraq-%s-%s-%s.zip", tag, runtime.GOOS, runtime.GOARCH)
	kit, err := zip.OpenReader(filepath.Join(root, tag, file))
	if err != nil {
		t.Fatal(err)
	}
	defer kit.Close()
	if err := os.CopyFS(root, kit); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "shanraq")
	cli := filepath.Join(source, "bin", "shnrq")
	if runtime.GOOS == "windows" {
		cli += ".exe"
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command(cli, args...)
		c.Dir = dir
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, b)
		}
		return string(b)
	}
	info := run(source, "version", "-json")
	if !strings.Contains(info, commit) || !strings.Contains(info, tag) {
		t.Fatal(info)
	}
	run(source, "new", "../shop", "example.com/shop", "--template", "web")
	shop := filepath.Join(root, "shop")
	run(shop, "resource", "products", "name:string")
	run(shop, "check")
	if !strings.Contains(run(shop, "routes"), "GET /api/products") {
		t.Fatal("missing product route")
	}
	run(source, "new", "../library", "--template", "api")
	library := filepath.Join(root, "library")
	run(library, "resource", "authors", "name:string")
	run(library, "resource", "books", "title:string", "author_id:ref(authors)")
	run(library, "admin", "books")
	run(library, "evolve", "books", "title:string", "author_id:ref(authors)", "price:money?")
	if spec := run(library, "openapi"); !strings.Contains(spec, `"/api/books/{id}"`) || !strings.Contains(spec, `"price"`) {
		t.Fatal("missing updated OpenAPI contract")
	}
	run(library, "check")
	if !strings.Contains(run(library, "routes"), "PUT /api/books/{id}") {
		t.Fatal("missing native book route")
	}
	run(source, "new", "../web", "example.com/web")
	web := filepath.Join(root, "web")
	run(web, "page", "about")
	run(web, "check")
	if !strings.Contains(run(web, "routes"), "GET /about") {
		t.Fatal("missing web route")
	}
	t.Log(info)
}
