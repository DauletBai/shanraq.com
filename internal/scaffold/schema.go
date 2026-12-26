package scaffold

import (
	"encoding/json"
	"fmt"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

var apiVersion = regexp.MustCompile(`^v[1-9][0-9]*$`)
var identifier = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$`)

type field struct {
	Name, Go, Kind, Type, Base, SQL, Target, Table string
	Nullable, Array                                bool
	Options                                        []string
}
type schema struct {
	Desk                                            bool `json:"-"`
	Name, Columns, Params, Updates, Example, Values string
	Fields, Links                                   []field
	Typed, Extended, HasEnum                        bool
	Strings                                         bool
	IDParam                                         int
}

func parse(name string, specs []string) (schema, error) {
	s := schema{Name: name}
	if name == "docs" || apiVersion.MatchString(name) {
		return s, fmt.Errorf("resource name %q is reserved for API documentation or versions", name)
	}
	if !identifier.MatchString(name) || len(name) > 63 || name == "vendor" || name == "main" || name == "init" || !token.IsIdentifier(name) {
		return s, fmt.Errorf("invalid resource name %q", name)
	}
	if len(specs) == 0 || len(specs) > 128 {
		return s, fmt.Errorf("expected 1 to 128 fields")
	}
	var columns, params, updates, values []string
	example := map[string]any{}
	seen := map[string]bool{}
	for _, spec := range specs {
		key, kind, found := strings.Cut(spec, ":")
		if !found || kind == "" {
			return s, fmt.Errorf("missing type for %q, use FIELD:TYPE (for example, name:string)", key)
		}
		switch key {
		case "tableoid", "xmin", "cmin", "xmax", "cmax", "ctid":
			return s, fmt.Errorf("field %q is a PostgreSQL system column", key)
		}
		if key == "id" {
			return s, fmt.Errorf("remove the id field, Shanraq generates it automatically")
		}
		if seen[key] {
			return s, fmt.Errorf("duplicate field %q, specify each field once", key)
		}
		if !identifier.MatchString(key) || len(key) > 63 {
			return s, fmt.Errorf("invalid field %q, use lowercase snake_case up to 63 characters", key)
		}
		seen[key] = true
		kind, nullable := strings.CutSuffix(kind, "?")
		f := field{Name: key, Kind: strings.SplitN(kind, "(", 2)[0], Type: kind, Nullable: nullable}
		for _, part := range strings.Split(key, "_") {
			f.Go += strings.ToUpper(part[:1]) + part[1:]
		}
		sample, seed, err := f.configure(name, kind)
		if err != nil {
			return s, fmt.Errorf("%s: %w", key, err)
		}
		if f.Table != "" {
			s.Links = append(s.Links, f)
			continue
		}
		f.Base = f.Type
		if nullable {
			f.Type = "*" + f.Type
			seed = "NULL"
			sample = nil
		}
		s.Strings = s.Strings || f.Base == "string" && len(f.Options) == 0
		s.HasEnum = s.HasEnum || len(f.Options) > 0
		s.Typed = s.Typed || strings.HasPrefix(f.Base, "types.")
		s.Extended = s.Extended || nullable || s.Typed
		example[key] = sample
		values = append(values, seed)
		col, param := strconv.Quote(key), fmt.Sprintf("$%d", len(columns)+1)
		columns = append(columns, col)
		params = append(params, param)
		updates = append(updates, col+" = "+param)
		s.Fields = append(s.Fields, f)
	}
	if len(columns) == 0 {
		return s, fmt.Errorf("expected at least one stored field")
	}
	s.IDParam = len(columns) + 1
	b, err := json.Marshal(example)
	s.Example = string(b)
	s.Values = strings.Join(values, ", ")
	s.Columns = strings.Join(columns, ", ")
	s.Params = strings.Join(params, ", ")
	s.Updates = strings.Join(updates, ", ")
	return s, err
}

func (f *field) configure(name, kind string) (any, string, error) {
	col := strconv.Quote(f.Name)
	switch kind {
	case "string":
		f.SQL = "TEXT"
		return "Sample", "'Sample'", nil
	case "bool":
		f.SQL = "BOOLEAN"
		return true, "true", nil
	case "int64":
		f.SQL = "BIGINT"
		return 1, "1", nil
	case "money":
		f.Type = "types.Money"
		f.SQL = "BIGINT"
		return 1250, "1250", nil
	case "uuid", "date", "datetime", "decimal":
		sample := map[string]string{"uuid": "3f90c931-64ab-4653-8564-91273aadbf13", "date": "2026-01-01", "datetime": "2026-01-01T00:00:00Z", "decimal": "12.50"}[kind]
		f.Type = "types." + map[string]string{"uuid": "UUID", "date": "Date", "datetime": "DateTime", "decimal": "Decimal"}[kind]
		f.SQL = map[string]string{"uuid": "UUID", "date": "DATE", "datetime": "TIMESTAMPTZ", "decimal": "NUMERIC CHECK (abs(" + col + ") < 1e20 AND scale(" + col + ") <= 18)"}[kind]
		return sample, "'" + sample + "'", nil
	case "jsonb":
		f.Type = "types.JSONB"
		f.SQL = "JSONB"
		return map[string]any{}, "'{}'", nil
	case "string[]", "int64[]", "bool[]":
		base := strings.TrimSuffix(kind, "[]")
		f.Type = "types.Array[" + base + "]"
		f.Array = true
		f.SQL = map[string]string{"string": "TEXT", "int64": "BIGINT", "bool": "BOOLEAN"}[base] + "[] CHECK (coalesce(array_ndims(" + col + "),1)=1 AND array_position(" + col + ",NULL) IS NULL)"
		return []any{}, "'{}'", nil
	}
	op, arg, ok := strings.Cut(kind, "(")
	if !ok || !strings.HasSuffix(arg, ")") {
		return nil, "", fmt.Errorf("unknown field type %q", kind)
	}
	arg = strings.TrimSuffix(arg, ")")
	switch op {
	case "enum":
		f.Options = strings.Split(arg, ",")
		seen := map[string]bool{}
		for _, v := range f.Options {
			if !identifier.MatchString(v) || len(v) > 63 || seen[v] {
				return nil, "", fmt.Errorf("invalid enum value %q", v)
			}
			seen[v] = true
		}
		f.Type = "string"
		f.SQL = "TEXT CHECK (" + col + " IN ('" + strings.Join(f.Options, "','") + "'))"
		return f.Options[0], "'" + f.Options[0] + "'", nil
	case "ref", "one", "many":
		if !identifier.MatchString(arg) || len(arg) > 63 {
			return nil, "", fmt.Errorf("invalid reference")
		}
		f.Target = arg
		if op == "many" {
			f.Table = name + "_" + f.Name
			if f.Nullable || len(f.Table) > 63 || f.Table == arg {
				return nil, "", fmt.Errorf("invalid join table")
			}
			return nil, "", nil
		}
		f.Type = "int64"
		f.SQL = "BIGINT REFERENCES " + strconv.Quote(arg) + " (id)"
		if op == "one" {
			f.SQL += " UNIQUE"
		}
		return 1, "1", nil
	}
	return nil, "", fmt.Errorf("unknown field type %q", kind)
}

func (f field) Definition() string {
	d := strconv.Quote(f.Name) + " " + f.SQL
	if !f.Nullable {
		d += " NOT NULL"
	}
	return d
}

func (f field) IndexSQL(name string) string {
	if f.Target == "" || strings.HasSuffix(f.SQL, " UNIQUE") {
		return ""
	}
	return fmt.Sprintf("CREATE INDEX ON %q (%q, id);", name, f.Name)
}

func (f field) JoinSQL(name string) string {
	return fmt.Sprintf(`CREATE TABLE "%s" (
 owner_id BIGINT NOT NULL REFERENCES "%s"(id) ON DELETE CASCADE,
 target_id BIGINT NOT NULL REFERENCES "%s"(id) ON DELETE CASCADE,
 PRIMARY KEY (owner_id,target_id)
);
CREATE INDEX ON "%s" (target_id,owner_id);`, f.Table, name, f.Target, f.Table)
}
