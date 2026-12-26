package scaffold

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func manifest(dir, name string) (schema, error) {
	path := filepath.Join(dir, "schema.json")
	st, err := os.Lstat(path)
	if err != nil {
		return schema{}, err
	}
	if !st.Mode().IsRegular() {
		return schema{}, fmt.Errorf("expected regular file %s", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return schema{}, err
	}
	var specs []string
	if err = json.Unmarshal(b, &specs); err != nil {
		return schema{}, err
	}
	return parse(name, specs)
}

func readModel(dir, name string, src []byte) (schema, error) {
	s, err := manifest(dir, name)
	if errors.Is(err, os.ErrNotExist) {
		return jsonSchema(name, src)
	}
	if err != nil {
		return schema{}, err
	}
	if !s.Extended {
		return jsonSchema(name, src)
	}
	generated, err := render("resource.go", s)
	if err != nil {
		return schema{}, err
	}
	if !bytes.Equal(src, generated) {
		return schema{}, errors.New("resource.go differs from schema.json, review changes before regenerating")
	}
	return s, nil
}

// Only generate changes with a known interpretation. Do not guess a rename,
// default, type cast or backfill. A down script is never executed automatically.
func changes(old, next schema) (string, string, error) {
	var up, down []string
	alter := "ALTER TABLE " + fmt.Sprintf("%q ", old.Name)
	previous := map[string]field{}
	for _, f := range slices.Concat(old.Fields, old.Links) {
		previous[f.Name] = f
	}
	for _, f := range slices.Concat(next.Fields, next.Links) {
		before, exists := previous[f.Name]
		delete(previous, f.Name)
		col := fmt.Sprintf("%q", f.Name)
		switch {
		case !exists && f.Table != "":
			up = append(up, f.JoinSQL(old.Name))
			down = append(down, fmt.Sprintf("DROP TABLE %q;", f.Table))
		case !exists && f.Nullable:
			up = append(up, alter+"ADD COLUMN "+f.Definition()+";")
			if idx := f.IndexSQL(old.Name); idx != "" {
				up = append(up, idx)
			}
			down = append(down, alter+"DROP COLUMN "+col+";")
		case !exists:
			return "", "", fmt.Errorf("add %s as nullable first, then backfill", f.Name)
		case before.SQL != f.SQL || before.Base != f.Base || before.Target != f.Target || before.Table != f.Table:
			return "", "", fmt.Errorf("manual migration required for %s", f.Name)
		case before.Nullable != f.Nullable:
			a, b := "DROP", "SET"
			if !f.Nullable {
				a, b = b, a
			}
			prefix := alter + "ALTER COLUMN " + col + " "
			up = append(up, prefix+a+" NOT NULL;")
			down = append(down, prefix+b+" NOT NULL;")
		}
	}
	if len(previous) > 0 {
		return "", "", errors.New("refusing to drop or rename fields automatically")
	}
	if len(up) == 0 {
		return "", "", nil
	}
	slices.Reverse(down)
	return strings.Join(up, "\n") + "\n", strings.Join(down, "\n") + "\n", nil
}

// Evolve compares the full desired schema with the last generated snapshot.
func Evolve(name string, specs []string) error {
	next, err := parse(name, specs)
	if err != nil {
		return err
	}
	dir := filepath.Join("internal", name)
	for _, path := range []string{"internal", dir, "migrations"} {
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("expected directory %s", path)
		}
	}
	lock := filepath.Join("migrations", ".shnrq-evolve")
	if err = os.Mkdir(lock, 0700); err != nil {
		return err
	}
	defer os.Remove(lock)
	old, err := manifest(dir, name)
	if err != nil {
		return err
	}
	up, down, err := changes(old, next)
	if err != nil || up == "" {
		return err
	}
	prefix, err := migrationPrefix(name)
	if err != nil {
		return err
	}
	prefix = strings.Replace(prefix, "_create_", "_alter_", 1)
	prior, updated := map[string][]byte{}, map[string][]byte{}
	for _, file := range []string{"resource.go", "resource_test.go", "postgres.go", "json_gen.go", "schema.json"} {
		path := filepath.Join(dir, file)
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("expected regular file %s", path)
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		prior[path] = current
		if file == "schema.json" {
			raw, _ := json.MarshalIndent(specs, "", "  ")
			updated[path] = append(raw, '\n')
			continue
		}
		if file == "resource_test.go" {
			file = "jet_resource_test.go"
		}
		expected, err := render(file, old)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, expected) {
			return fmt.Errorf("preserving edited %s, merge schema manually", path)
		}
		updated[path], err = render(file, next)
		if err != nil {
			return err
		}
	}
	migrations := map[string][]byte{prefix + "up.sql": []byte(up), prefix + "down.sql": []byte(down)}
	if err = writeNew(migrations); err != nil {
		return err
	}
	var written []string
	for path, data := range updated {
		if err = replaceGenerated(path, data); err != nil {
			for _, p := range written {
				err = errors.Join(err, replaceGenerated(p, prior[p]))
			}
			for p := range migrations {
				err = errors.Join(err, os.Remove(p))
			}
			return err
		}
		written = append(written, path)
	}
	return nil
}
