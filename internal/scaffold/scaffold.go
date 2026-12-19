// Package scaffold implements the shnrq CLI's offline project generator.
package scaffold

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"shanraq.com/assets"
	"shanraq.com/examples/shop"
	"shanraq.com/internal/gotool"
	"shanraq.com/postgres"
	"shanraq.com/view"
)

//go:embed templates/* starter
var files embed.FS

func render(name string, data any) ([]byte, error) {
	t, err := template.ParseFS(files, "templates/"+name+".tmpl")
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err = t.Execute(&b, data); err != nil {
		return nil, err
	}
	if strings.HasSuffix(name, ".go") {
		return format.Source(b.Bytes())
	}
	return b.Bytes(), nil
}

func goOutput(dir string, args ...string) (string, error) {
	cmd := gotool.Command(context.Background(), "go", args...)
	cmd.Dir = dir
	b, err := cmd.Output()
	if err != nil {
		if e, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("go %s: %w: %s", args[0], err, e.Stderr)
		}
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// New pins the installed module version or links the app to a local checkout.
func New(dir, module, local, installed, kind string) error {
	if module == "shanraq.com" {
		return errors.New("choose a module other than shanraq.com")
	}
	if installed != "" && local == "" {
		if !strings.HasPrefix(installed, "v") {
			return errors.New("expected a versioned CLI")
		}
		return create(dir, module, kind, true, "-require=shanraq.com@"+installed)
	}
	if local == "" {
		var err error
		local, err = goOutput(".", "list", "-m", "-f", "{{.Dir}}", "shanraq.com")
		if err != nil {
			return fmt.Errorf("use new -local /path/to/shanraq.com: %w", err)
		}
	}
	root, err := filepath.Abs(local)
	if err != nil {
		return err
	}
	info, err := goOutput(root, "list", "-m", "-f", "{{.Path}} {{.GoVersion}}")
	if err != nil {
		return err
	}
	path, version, found := strings.Cut(info, " ")
	if path != "shanraq.com" || !found {
		return errors.New("expected a local shanraq.com checkout")
	}
	return create(dir, module, kind, false, "-go="+version, "-require=shanraq.com@v0.0.0", "-replace=shanraq.com="+root)
}

func create(dir, module, kind string, download bool, edits ...string) error {
	err := os.Mkdir(dir, 0755)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("choose a new project directory, existing files are preserved: %w", err)
	}
	if err != nil {
		return err
	}
	// Only remove files created by this command on failure.
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(dir)
		}
	}()
	if _, err = goOutput(dir, "mod", "init", "--", module); err != nil {
		return err
	}
	defer func() {
		if !ok {
			_ = os.Remove(filepath.Join(dir, "go.sum"))
			_ = os.Remove(filepath.Join(dir, "go.mod"))
		}
	}()
	if kind == "ecommerce" {
		mod, e := shop.Files.ReadFile("go.mod.tmpl")
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(dir, "go.mod"), mod, 0644); e != nil {
			return e
		}
		edits = append([]string{"-module=" + module, "-dropreplace=shanraq.com"}, edits...)
		sum, e := shop.Files.ReadFile("go.sum.tmpl")
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(dir, "go.sum"), sum, 0644); e != nil {
			return e
		}
	}
	if _, err = goOutput(dir, append([]string{"mod", "edit"}, edits...)...); err != nil {
		return err
	}
	if download {
		if _, err = goOutput(dir, "mod", "download", "shanraq.com"); err != nil {
			return fmt.Errorf("restore the module cache with go install or use new -local: %w", err)
		}
	}
	output := map[string][]byte{
		filepath.Join(dir, ".gitignore"): []byte("/bin/\n.env\n.env.*\n*.local\n/secrets/\n*.key\n*.pem\n"),
	}
	if kind == "ecommerce" {
		err = copyShop(dir, output)
		ok = err == nil
		return err
	}
	for _, file := range []string{"main.go", "main_test.go", "routes_gen.go"} {
		b, err := render(file, wiringData{API: true})
		if err != nil {
			return err
		}
		output[filepath.Join(dir, file)] = b
	}
	var dirs []string
	defer func() {
		if !ok {
			for _, d := range slices.Backward(dirs) {
				_ = os.Remove(d)
			}
		}
	}()
	migrations := filepath.Join(dir, "migrations")
	if err = os.Mkdir(migrations, 0755); err != nil {
		return err
	}
	dirs = append(dirs, migrations)
	output[filepath.Join(migrations, "000000_runtime.up.sql")] = []byte(postgres.RuntimeSQL)
	output[filepath.Join(migrations, "000000_runtime_distributed.up.sql")] = []byte(postgres.DistributedSQL)
	output[filepath.Join(migrations, "000000_runtime_cache.up.sql")] = []byte(postgres.CacheSQL)
	output[filepath.Join(migrations, "000000_runtime_ratelimit.up.sql")] = []byte(postgres.RateLimitSQL)
	output[filepath.Join(migrations, "000000_sessions.up.sql")] = []byte(postgres.SessionsSQL)
	output[filepath.Join(migrations, "000000_sessions_security.up.sql")] = []byte(postgres.SecuritySQL)
	output[filepath.Join(migrations, "000000_user_notifications.up.sql")] = []byte(postgres.NotificationsSQL)
	output[filepath.Join(migrations, "000000_user_storage.up.sql")] = []byte(postgres.StorageSQL)
	err = fs.WalkDir(files, "starter", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "starter" {
			return err
		}
		target := filepath.Join(dir, strings.TrimPrefix(path, "starter/"))
		if d.IsDir() {
			if err = os.Mkdir(target, 0755); err == nil {
				dirs = append(dirs, target)
			}
			return err
		}
		output[target], err = files.ReadFile(path)
		return err
	})
	if err != nil {
		return err
	}
	for source, target := range map[string]string{
		"brand/shanraq-light.svg":      "public/shanraq-light.svg",
		"pulse-line.svg":               "public/pulse-line.svg",
		"brand/shanraq.svg":            "public/shanraq.svg",
		"brand/readme-pulse.svg":       "public/pulse.svg",
		"brand/readme-pulse-still.svg": "public/pulse-still.svg",
		"theme.css":                    "public/theme.css",
		"theme.js":                     "public/theme.js",
		"toggle.html":                  "views/partials/theme.html",
	} {
		output[filepath.Join(dir, target)], err = assets.Files.ReadFile(source)
		if err != nil {
			return err
		}
	}
	if err = writeNew(output); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeNew(output map[string][]byte) (err error) {
	var created []string
	defer func() {
		if err != nil {
			for _, path := range created {
				_ = os.Remove(path)
			}
		}
	}()
	for path, data := range output {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		created = append(created, path)
		_, writeErr := f.Write(data)
		if err = errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

type binding struct{ Alias, Path string }

type wiringData struct {
	Legacy, API bool
	Deps        []binding
}

func routes(extra string) ([]byte, error) {
	module, err := goOutput(".", "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		return nil, err
	}
	if module == "shanraq.com" {
		return nil, errors.New("run this command from the generated application's root")
	}
	matches, err := filepath.Glob("internal/*/resource.go")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, file := range matches {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if bytes.HasPrefix(b, []byte("// Shanraq resource\n")) {
			names = append(names, filepath.Base(filepath.Dir(file)))
		}
	}
	if extra != "" {
		names = append(names, extra)
	}
	slices.Sort(names)
	var deps []binding
	for i, name := range names {
		deps = append(deps, binding{fmt.Sprintf("r%d", i+1), module + "/internal/" + name})
	}
	// Earlier starters generated resources accepting only *http.ServeMux.
	current, err := os.ReadFile(wiring)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	main, err := os.ReadFile("main.go")
	if err != nil {
		return nil, err
	}
	return render("routes_gen.go", wiringData{
		Legacy: bytes.Contains(current, []byte("mux *http.ServeMux")),
		API:    bytes.Contains(current, []byte("service *api.API")) || len(current) == 0 && bytes.Contains(main, []byte("api.New(")),
		Deps:   deps,
	})
}

const wiring = "routes_gen.go"

// CheckWire compares registrations without modifying the project.
func CheckWire() error {
	current, err := os.ReadFile(wiring)
	if err != nil {
		return err
	}
	expected, err := routes("")
	if err != nil {
		return err
	}
	if !bytes.Equal(current, expected) {
		return errors.New("routes_gen.go is out of date; review changes before running shnrq wire")
	}
	return nil
}

// Wire rebuilds the generated file, leaving hand-written routes alone.
func Wire() error {
	current, err := os.ReadFile(wiring)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !bytes.HasPrefix(current, []byte("// Code generated by shnrq wire. DO NOT EDIT.\n")) {
		return errors.New("refusing to overwrite custom routes_gen.go")
	}
	b, err := routes("")
	if err != nil {
		return err
	}
	return replaceGenerated(wiring, b)
}

func replaceGenerated(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".shnrq-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(b)
	if err = errors.Join(writeErr, tmp.Chmod(0644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

var version = regexp.MustCompile(`^([0-9]+)_`)

func migrationPrefix(name string) (string, error) {
	entries, err := os.ReadDir("migrations")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	n := 0
	for _, e := range entries {
		m := version.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, err := strconv.Atoi(m[1])
		if err != nil || v >= 999999 {
			return "", fmt.Errorf("migration number out of range: %s", e.Name())
		}
		n = max(v, n)
	}
	return fmt.Sprintf("migrations/%06d_create_%s.", n+1, name), nil
}

// Resource writes editable source files, paired migrations and explicit constructor calls.
func Resource(name string, specs []string) error {
	model, err := parse(name, specs)
	if err != nil {
		return err
	}
	if err = CheckWire(); err != nil {
		return err
	}
	updated, err := routes(name)
	if err != nil {
		return err
	}
	dir := filepath.Join("internal", name)
	prefix, err := migrationPrefix(name)
	if err != nil {
		return err
	}
	output := map[string][]byte{}
	for _, file := range []string{"resource.go", "json_gen.go", "api.go", "postgres.go", "resource_test.go", "up.sql", "down.sql", "seed.sql"} {
		path := filepath.Join(dir, file)
		if file == "seed.sql" {
			path = filepath.Join("seeds", name+".sql")
		} else if strings.HasSuffix(file, ".sql") {
			path = prefix + file
		}
		b, err := render(file, model)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		output[path] = b
	}
	for _, parent := range []string{"internal", "migrations", "seeds"} {
		if err = os.Mkdir(parent, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(parent)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("expected directory %s", parent)
		}
	}
	if err = os.Mkdir(dir, 0755); err != nil {
		return err
	}
	if err = writeNew(output); err != nil {
		_ = os.Remove(dir)
		return err
	}
	if err = replaceGenerated(wiring, updated); err != nil {
		for path := range output {
			_ = os.Remove(path)
		}
		_ = os.Remove(dir)
		return err
	}
	return nil
}

// Page creates an explicitly public static page without changing application code.
func Page(slug string) error {
	if !view.ValidSlug(slug) {
		return fmt.Errorf("invalid or reserved page slug %q", slug)
	}
	root, err := os.OpenRoot("views/pages")
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Mkdir("public", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	path := "public/" + slug + ".html"
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	title := strings.ToUpper(slug[:1]) + strings.ReplaceAll(slug[1:], "-", " ")
	_, err = fmt.Fprintf(f, "{{define \"title\"}}%s{{end}}\n<h1>%s</h1>\n", title, title)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = root.Remove(path)
	}
	return err
}

func copyShop(dir string, output map[string][]byte) (err error) {
	var dirs []string
	defer func() {
		if err == nil {
			return
		}
		// Only empty directories are removed on failure.
		for _, path := range dirs {
			_ = os.Remove(path)
		}
	}()
	for _, name := range []string{"public", "migrations"} {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0755); err != nil {
			return err
		}
		dirs = append(dirs, path)
	}
	output[filepath.Join(dir, "migrations", "000000_sessions.up.sql")] = []byte(postgres.SessionsSQL)
	output[filepath.Join(dir, "migrations", "000000_sessions_security.up.sql")] = []byte(postgres.SecuritySQL)
	err = fs.WalkDir(shop.Files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".tmpl") {
			return err
		}
		output[filepath.Join(dir, strings.TrimPrefix(path, "_app/"))], err = shop.Files.ReadFile(path)
		return err
	})
	if err != nil {
		return err
	}
	return writeNew(output)
}
