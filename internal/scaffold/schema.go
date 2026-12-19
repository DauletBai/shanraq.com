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

type field struct{ Name, Go, Type, SQL string }
type schema struct {
	Name, Columns, Params, Updates, Example, Values string
	Fields                                          []field
	Strings                                         bool
	IDParam                                         int
}

func parse(name string, specs []string) (schema, error) {
	s := schema{Name: name, IDParam: len(specs) + 1}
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
	for i, spec := range specs {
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
		if _, dup := example[key]; dup {
			return s, fmt.Errorf("duplicate field %q, specify each field once", key)
		}
		if !identifier.MatchString(key) || len(key) > 63 {
			return s, fmt.Errorf("invalid field %q, use lowercase snake_case up to 63 characters", key)
		}
		f := field{Name: key, Type: kind}
		for _, part := range strings.Split(key, "_") {
			f.Go += strings.ToUpper(part[:1]) + part[1:]
		}
		switch kind {
		case "string":
			f.SQL = "TEXT"
			values = append(values, "'Sample'")
			example[key] = "Sample"
			s.Strings = true
		case "int64":
			f.SQL = "BIGINT"
			values = append(values, "1")
			example[key] = 1
		case "bool":
			f.SQL = "BOOLEAN"
			values = append(values, "true")
			example[key] = true
		default:
			return s, fmt.Errorf("%q: expected string, int64 or bool", spec)
		}
		col, param := strconv.Quote(key), fmt.Sprintf("$%d", i+1)
		columns = append(columns, col)
		params = append(params, param)
		updates = append(updates, col+" = "+param)
		s.Fields = append(s.Fields, f)
	}
	b, err := json.Marshal(example)
	s.Example = string(b)
	s.Values = strings.Join(values, ", ")
	s.Columns = strings.Join(columns, ", ")
	s.Params = strings.Join(params, ", ")
	s.Updates = strings.Join(updates, ", ")
	return s, err
}
