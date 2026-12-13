package api

import (
	"encoding/json/v2"
	"net/http"
	"strconv"

	"shanraq.com/resource"
)

type object = map[string]any

// OpenAPI returns a deterministic snapshot without request-time introspection.
func (a *API) OpenAPI() ([]byte, error) {
	return json.Marshal(object{
		"openapi":    "3.1.1",
		"info":       object{"title": a.title, "version": a.version},
		"paths":      a.paths,
		"components": object{"schemas": a.schemas},
	}, json.Deterministic(true))
}

func problemSchema() object {
	return object{"type": "object", "required": []string{"type", "title", "status", "code"}, "properties": object{
		"type": object{"type": "string", "const": "about:blank"}, "title": object{"type": "string"},
		"status": object{"type": "integer", "minimum": 400, "maximum": 599}, "code": object{"type": "string"},
		"fields": object{"type": "object", "additionalProperties": object{"type": "string"}}, "request_id": object{"type": "string"},
	}}
}

func ref(name string) object                     { return object{"$ref": "#/components/schemas/" + name} }
func content(media string, schema object) object { return object{media: object{"schema": schema}} }
func parameter(name, in string, schema object) object {
	return object{"name": name, "in": in, "required": in == "path", "schema": schema}
}

func describe[T any](a *API, base, name string, fields []Field[T]) {
	props, input := object{}, object{}
	var required, sorts []string
	params := []object{
		parameter("limit", "query", object{"type": "integer", "default": 50, "minimum": 1, "maximum": resource.MaxPageSize}),
		parameter("cursor", "query", object{"type": "string", "description": "Use next_cursor with the same filters and order."}),
	}
	for _, f := range fields {
		if f.value == nil || props[f.name] != nil {
			panic("api: duplicate or invalid column")
		}
		schema := object{"type": f.kind}
		if f.kind == "integer" {
			schema["format"] = "int64"
			schema["minimum"] = int64(-1 << 63)
			schema["maximum"] = int64(1<<63 - 1)
		}
		if f.name == "id" {
			schema["minimum"] = 1
		} else {
			input[f.name] = schema
			required = append(required, f.name)
		}
		props[f.name] = schema
		sorts = append(sorts, f.name, "-"+f.name)
		params = append(params, parameter("filter["+f.name+"]", "query", schema))
	}
	params = append(params, parameter("sort", "query", object{"type": "string", "enum": sorts, "default": "id"}))
	a.schemas[name+".Input"] = object{"type": "object", "properties": input, "required": required, "additionalProperties": false}
	a.schemas[name+".Model"] = object{"type": "object", "properties": props, "required": append([]string{"id"}, required...), "additionalProperties": false}
	a.schemas[name+".Page"] = object{"type": "object", "required": []string{"items", "next_cursor"}, "properties": object{
		"items": object{"type": "array", "items": ref(name + ".Model")}, "next_cursor": object{"type": "string", "description": "Empty at the end of the collection."},
	}}
	op := func(action string, status int, item, body bool) object {
		result := object{"description": http.StatusText(status)}
		responses := object{strconv.Itoa(status): result}
		if status != 204 {
			schema := ref(name + ".Model")
			if action == "List" {
				schema = ref(name + ".Page")
			}
			result["content"] = content("application/json", schema)
		}
		summary := action + " " + name
		if item {
			summary = action + " by ID"
		} else if action == "Create" {
			summary = "Create a record"
		}
		operation := object{"summary": summary, "tags": []string{name}, "operationId": a.version + "_" + action + "_" + name, "responses": responses}
		codes := []int{400, 405, 500}
		if item {
			operation["parameters"] = []object{parameter("id", "path", props["id"].(object))}
			codes = append(codes, 404)
		} else if action == "List" {
			operation["parameters"] = params
		}
		if body {
			operation["requestBody"] = object{"required": true, "content": content("application/json", ref(name+".Input"))}
			codes = append(codes, 413, 415, 422)
		}
		for _, code := range codes {
			responses[strconv.Itoa(code)] = object{"description": http.StatusText(code), "content": content("application/problem+json", ref("Problem"))}
		}
		return operation
	}
	a.paths[base] = object{"get": op("List", 200, false, false), "post": op("Create", 201, false, true)}
	a.paths[base+"/{id}"] = object{"get": op("Get", 200, true, false), "put": op("Replace", 200, true, true), "delete": op("Delete", 204, true, false)}
}
