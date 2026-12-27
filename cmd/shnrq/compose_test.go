package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shanraq.com/internal/scaffold"
)

func TestComposeApplication(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(root, "examples/orders/blueprint.json")
	dir := t.TempDir()
	app := filepath.Join(dir, "sales")
	if err := compose([]string{"-check", plan}); err != nil {
		t.Fatal(err)
	}
	args := []string{"-local", root, plan, app}
	if err := compose(args); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(app, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	src := read("internal/orders/desk/business.go")
	for _, part := range []string{"Order number", "deputy", "BackupMinutes: 15", "director", "10000", "admin.Workflow", "maximum_64", "minimum_1"} {
		if !strings.Contains(src, part) {
			t.Errorf("missing %q", part)
		}
	}
	sql := read("review.sql")
	if strings.Index(sql, "customers") < 0 || strings.Index(sql, "orders") <= strings.Index(sql, "customers") {
		t.Fatal("migration order")
	}
	entry := read("cmd/workspace/main.go")
	if !strings.Contains(read("cmd/workspace/main_test.go"), "TestCompanyRegistry") {
		t.Fatal("missing workspace tests")
	}
	for _, part := range []string{"admin.NewSuite", "ADMIN_TENANTS", "admin.WorkspaceHosts", "/internal/orders/desk", "/internal/customers/desk"} {
		if !strings.Contains(entry, part) {
			t.Fatal(part)
		}
	}
	if !strings.Contains(read("cloud.plan.json"), "./cmd/workspace") || strings.Contains(read("cloud.plan.json"), "admin_") {
		t.Fatal("missing panel")
	}
	if err := compose(args); err == nil {
		t.Fatal("accepted existing directory")
	}
	t.Chdir(app)
	if err := scaffold.PostgresAdmin("customers"); err == nil {
		t.Fatal("allowed a second admin entry point")
	}
	if err := scaffold.Evolve("customers", []string{"name:string", "email:string?", "city:string?"}); err != nil {
		t.Fatal(err)
	}
	fields := read("internal/customers/desk/fields_gen.go")
	if !strings.Contains(fields, "package desk") || !strings.Contains(fields, `Name: "city"`) || read("cmd/workspace/main.go") != entry {
		t.Fatal("workspace evolution lost generated fields or modified main")
	}
}

func TestInvalidBlueprint(t *testing.T) {
	raw, err := os.ReadFile("../../examples/orders/blueprint.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"ref(customers)", "ref(accounts)"}, {"string?", "ref(orders)"}, {"director", "manager"},
		{"\"approval\": false", "\"approval\": null"}, {"\"approval\": false", "\"approve\": false"},
		{`"min": "1"`, `"min": "1", "max": "0"`},
		{`"min": "1"`, `"min": "1+1"`},
		{`"max": "64"`, `"max": "-1"`},
		{`"min": "1"`, `"min": "9223372036854775808"`},
		{"sales-desk", "../escape"}, {"\"version\": 1", "\"version\": 1, \"version\": 1"},
	} {
		data := bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1)
		if _, err := scaffold.ReadBlueprint(data); err == nil {
			t.Errorf("accepted %q", pair[1])
		}
	}
}
