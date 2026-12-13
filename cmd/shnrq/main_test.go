package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shop")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	create := []string{"new", dir, "example.kz/shop"}
	if err := run(create); err != nil {
		t.Fatal(err)
	}
	if err := run(create); err == nil {
		t.Fatal("overwrote existing project")
	}
	t.Chdir(dir)
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, args := range [][]string{
		{"notification", "../bad"}, {"notification", "main"}, {"notification", "func"}, {"notification", "bad-name"},
		{"resource", "../bad", "ok:bool"},
		{"resource", "main", "ok:bool"},
		{"resource", "bad", "id:int64"},
		{"resource", "bad", "value:string", "value:int64"},
		{"resource", "bad", "name:text"},
	} {
		if err := run(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if _, err := os.Stat("internal"); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote files")
	}
	if err := run([]string{"page", "about-us"}); err != nil {
		t.Fatal(err)
	}
	if run([]string{"page", "about-us"}) == nil || run([]string{"page", "../bad"}) == nil {
		t.Fatal("unsafe page write")
	}
	read("views/pages/public/about-us.html")
	createNotification := []string{"notification", "report_ready"}
	if err := run(createNotification); err != nil {
		t.Fatal(err)
	}
	const example = "internal/notifications/report_ready/"
	html := read(example + "en.html")
	if run(createNotification) == nil || !bytes.Equal(html, read(example+"en.html")) {
		t.Fatal("overwrote existing notification")
	}
	read(example + "kk.txt")
	read(example + "ru.html")
	read("migrations/000000_user_notifications.up.sql")
	read("migrations/000000_user_storage.up.sql")
	read("migrations/000000_runtime_cache.up.sql")
	read("migrations/000000_runtime_ratelimit.up.sql")
	products := []string{"resource", "products", "name:string", "price_tiyn:int64", "active:bool"}
	if err := run(products); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"resource", "orders", "total:int64"}); err != nil {
		t.Fatal(err)
	}
	if err := run(products); err == nil {
		t.Fatal("overwrote resource")
	}
	for _, file := range []string{"migrations/000000_runtime.up.sql", "migrations/000000_sessions.up.sql", "migrations/000000_sessions_security.up.sql", "views/layouts/base.html", "views/pages/home.html", "views/partials/header.html", "public/app.css", "seeds/products.sql", "migrations/000001_create_products.up.sql"} {
		read(file)
	}
	read("migrations/000002_create_orders.down.sql")
	if !strings.Contains(string(read("internal/products/postgres.go")), `"price_tiyn" = $2, "active" = $3 WHERE "id" = $4`) {
		t.Error("bad update parameters")
	}
	if !bytes.Contains(read("go.mod"), []byte("go 1.27.5")) {
		t.Error("wrong module version")
	}
	before := read("routes_gen.go")
	for _, cmd := range [][]string{{"generate", "./..."}, {"test", "./..."}} {
		c := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), cmd...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", cmd, err, out)
		}
	}
	if !bytes.Equal(before, read("routes_gen.go")) {
		t.Error("unstable wiring")
	}
	custom := []byte("package main\n")
	if err := os.WriteFile("routes_gen.go", custom, 0644); err != nil {
		t.Fatal(err)
	}
	if run([]string{"wire"}) == nil || run([]string{"resource", "books", "title:string"}) == nil || !bytes.Equal(custom, read("routes_gen.go")) {
		t.Error("ignored custom wiring")
	}
}
