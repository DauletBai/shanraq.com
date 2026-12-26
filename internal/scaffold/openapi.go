package scaffold

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type object = map[string]any

func fieldSchema(f field) object {
	var spec object
	switch f.Base {
	case "string":
		spec = object{"type": "string", "minLength": 1}
		if len(f.Options) > 0 {
			spec["enum"] = f.Options
		}
	case "bool":
		spec = object{"type": "boolean"}
	case "int64", "types.Money":
		spec = object{"type": "integer", "format": "int64"}
		if f.Target != "" {
			spec["minimum"] = 1
			spec["x-references"] = f.Target
		}
		if f.Base == "types.Money" {
			spec["description"] = "Integer minor units in the application currency"
		}
	case "types.Date":
		spec = object{"type": "string", "format": "date"}
	case "types.DateTime":
		spec = object{"type": "string", "format": "date-time", "pattern": `^[0-9-]+T[0-9:]+([.][0-9]{1,6})?(Z|[+-][0-9]{2}:[0-9]{2})$`}
	case "types.UUID":
		spec = object{"type": "string", "format": "uuid"}
	case "types.Decimal":
		spec = object{"type": "string", "pattern": `^-?(0|[1-9][0-9]{0,19})([.][0-9]{1,18})?$`}
	case "types.JSONB":
		spec = object{"not": object{"type": "null"}}
	case "types.Array[string]", "types.Array[int64]", "types.Array[bool]":
		base := strings.TrimSuffix(strings.TrimPrefix(f.Base, "types.Array["), "]")
		item := object{"type": "string"}
		if base != "string" {
			item = fieldSchema(field{Base: base})
		}
		spec = object{"type": "array", "items": item}
	default:
		panic("unsupported schema field: " + f.Base)
	}
	if f.Nullable {
		return object{"anyOf": []object{spec, {"type": "null"}}}
	}
	return spec
}

func modelSchema(s schema, output bool) object {
	props := object{}
	var required []string
	if output {
		props["id"] = object{"type": "integer", "format": "int64", "minimum": 1}
		required = append(required, "id")
	}
	for _, f := range s.Fields {
		props[f.Name] = fieldSchema(f)
		if output || !f.Nullable {
			required = append(required, f.Name)
		}
	}
	obj := object{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		obj["required"] = required
	}
	return obj
}

func reference(name string) object { return object{"$ref": "#/components/schemas/" + name} }
func content(schema object) object { return object{"application/json": object{"schema": schema}} }

func operations(name string, item bool) object {
	path := object{}
	model := reference(name + ".Model")
	methods := []string{"get", "post"}
	if item {
		methods = []string{"get", "put", "delete"}
		path["parameters"] = []object{{"name": "id", "in": "path", "required": true, "schema": object{"type": "integer", "format": "int64", "minimum": 1}}}
	}
	for _, method := range methods {
		op := object{"tags": []string{name}}
		success := object{"description": "Success"}
		code := "200"
		switch method {
		case "post", "put":
			op["requestBody"] = object{"required": true, "content": content(reference(name + ".Input"))}
			if method == "post" {
				code = "201"
			}
		case "delete":
			code = "204"
		case "get":
			if !item {
				op["parameters"] = []object{
					{"name": "after", "in": "query", "schema": object{"type": "integer", "format": "int64", "minimum": 0, "default": 0}},
					{"name": "limit", "in": "query", "schema": object{"type": "integer", "minimum": 1, "maximum": 100, "default": 50}},
				}
			}
		}
		if method == "get" && !item {
			success["content"] = content(object{"type": "array", "items": model})
		} else if code != "204" {
			success["content"] = content(model)
		}
		op["responses"] = object{code: success, "default": object{"description": "Action error", "content": content(reference("Problem"))}}
		path[method] = op
	}
	return path
}

// OpenAPI describes the generated development CRUD routes only. Fail closed
// if generated inputs have changed since the snapshot was written.
func OpenAPI() ([]byte, error) {
	if err := CheckWire(); err != nil {
		return nil, err
	}
	files, err := filepath.Glob("internal/*/resource.go")
	if err != nil {
		return nil, err
	}
	paths := object{}
	schemas := object{"Problem": object{"type": "object", "required": []string{"error"}, "properties": object{"error": object{"type": "string"}, "fields": object{"type": "object", "additionalProperties": object{"type": "string"}}}}}
	for _, file := range files {
		dir := filepath.Dir(file)
		name := filepath.Base(dir)
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(data, []byte("// Shanraq resource\n")) {
			continue
		}
		s, err := manifest(dir, name)
		if err != nil {
			return nil, fmt.Errorf("%s needs a current schema snapshot: %w", name, err)
		}
		expected, err := render("resource.go", s)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(data, expected) {
			return nil, fmt.Errorf("%s differs from its schema snapshot", file)
		}
		schemas[name+".Input"] = modelSchema(s, false)
		schemas[name+".Model"] = modelSchema(s, true)
		base := "/api/" + name
		paths[base] = operations(name, false)
		paths[base+"/{id}"] = operations(name, true)
	}
	if len(paths) == 0 {
		return nil, errors.New("no generated resources")
	}
	return json.MarshalIndent(object{"openapi": "3.1.0", "info": object{"title": "Shanraq development resources", "version": "dev"}, "paths": paths, "components": object{"schemas": schemas}}, "", "  ")
}
