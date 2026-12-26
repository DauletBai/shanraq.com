package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func adminDir(name string) string { return filepath.Join("cmd", "admin_"+name) }

// Admin adds a separate development command without registering public routes.
func Admin(name string) error { return generateAdmin(name, "admin_main.go") }

// PostgresAdmin generates a dedicated, opt-in PostgreSQL command.
func PostgresAdmin(name string) error { return generateAdmin(name, "admin_postgres.go") }

func generateAdmin(name, entry string) error {
	if !identifier.MatchString(name) || len(name) > 63 {
		return errors.New("invalid resource name")
	}
	dir := filepath.Join("internal", name)
	for _, d := range []string{"internal", dir} {
		if st, err := os.Lstat(d); err != nil || !st.IsDir() {
			return fmt.Errorf("expected directory %s", d)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "desk", "fields_gen.go")); err == nil {
		return errors.New("model already belongs to a generated workspace")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s, err := manifest(dir, name)
	if err != nil {
		return err
	}
	if err = CheckWire(); err != nil {
		return err
	}
	module, err := goOutput(".", "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		return err
	}
	out := adminDir(name)
	main, err := render(entry, binding{name, module + "/internal/" + name})
	if err != nil {
		return err
	}
	fields, err := render("admin_fields.go", s)
	if err != nil {
		return err
	}
	files := map[string][]byte{
		filepath.Join(out, "main.go"):       main,
		filepath.Join(out, "fields_gen.go"): fields,
	}
	for _, file := range []string{"resource.go", "service_gen.go"} {
		path := filepath.Join(dir, file)
		expected, err := render(file, s)
		if err != nil {
			return err
		}
		st, err := os.Lstat(path)
		if file == "service_gen.go" && errors.Is(err, os.ErrNotExist) {
			files[path] = expected
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("expected regular file %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, expected) {
			return fmt.Errorf("preserving edited %s, review model before generating admin", path)
		}
	}
	if err = os.Mkdir("cmd", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if st, err := os.Lstat("cmd"); err != nil || !st.IsDir() {
		return errors.New("expected cmd directory")
	}
	if err = os.Mkdir(out, 0755); err != nil {
		return err
	}
	if err = writeNew(files); err != nil {
		_ = os.Remove(out)
	}
	return err
}

// A preview is optional. Include its generated fields in the same rollback
// boundary as the model, without touching the developer's main.go.
func adminFieldsPath(name string) (string, error) {
	desk := filepath.Join("internal", name, "desk")
	if st, err := os.Lstat(desk); err == nil {
		if !st.IsDir() {
			return "", errors.New("expected desk directory")
		}
		fields := filepath.Join(desk, "fields_gen.go")
		if _, err := os.Lstat(fields); err == nil {
			return fields, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dir := adminDir(name)
	for _, d := range []string{"cmd", dir} {
		st, err := os.Lstat(d)
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if err != nil || !st.IsDir() {
			return "", fmt.Errorf("expected directory %s", d)
		}
	}
	return filepath.Join(dir, "fields_gen.go"), nil
}
