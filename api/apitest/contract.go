// Package apitest checks Shanraq resource responses against the OpenAPI
// schema subset emitted by package api. It is intended for application tests.
package apitest

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"mime"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type schema struct {
	Ref              string `json:"$ref"`
	Type             string
	Const            string
	Properties       map[string]*schema
	Required         []string
	Items            *schema
	Additional       json.RawMessage `json:"additionalProperties"`
	Minimum, Maximum *int64
}

type response struct {
	Content map[string]struct{ Schema *schema }
}
type operation struct {
	Responses   map[string]response
	RequestBody response
}

// Contract is parsed once per test.
type Contract struct {
	Paths      map[string]map[string]operation
	Components struct{ Schemas map[string]*schema }
}

func Parse(t testing.TB, data []byte) *Contract {
	t.Helper()
	var c Contract
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c.Paths == nil || c.Components.Schemas == nil {
		t.Fatal("missing OpenAPI paths or schemas")
	}
	return &c
}

// Check verifies the declared status, content type and JSON shape. Pass the
// contract path (for example /api/v1/products/{id}) and the expected status.
func (c *Contract) Check(t testing.TB, method, path string, want int, w *httptest.ResponseRecorder) {
	t.Helper()
	res, ok := c.Paths[path][strings.ToLower(method)].Responses[strconv.Itoa(want)]
	if !ok {
		t.Fatalf("undocumented response: %s %s %d", method, path, want)
	}
	if w.Code != want {
		t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
	}
	if want == 204 {
		if len(res.Content) != 0 || w.Body.Len() != 0 {
			t.Fatal("expected empty 204")
		}
		return
	}
	media, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if err != nil || res.Content[media].Schema == nil {
		t.Fatalf("undocumented response type %q for %s %s", media, method, path)
	}
	if media == "application/problem+json" {
		var detail struct {
			Status int `json:"status"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil || detail.Status != want {
			t.Fatalf("%s %s: problem status does not match HTTP %d", method, path, want)
		}
	}
	if err := c.validate(res.Content[media].Schema, w.Body.Bytes()); err != nil {
		t.Fatalf("%s %s response: %v", method, path, err)
	}
}

// CheckInput validates a JSON request fixture before submitting it.
func (c *Contract) CheckInput(t testing.TB, method, path string, body []byte) {
	t.Helper()
	s := c.Paths[path][strings.ToLower(method)].RequestBody.Content["application/json"].Schema
	if err := c.validate(s, body); err != nil {
		t.Fatalf("%s %s request: %v", method, path, err)
	}
}

func (c *Contract) validate(s *schema, body []byte) error {
	if !jsontext.Value(body).IsValid() {
		return fmt.Errorf("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return err
	}
	return c.check(s, v, "$")
}

func (c *Contract) check(s *schema, v any, path string) error {
	if s != nil && s.Ref != "" {
		s = c.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")]
	}
	if s == nil {
		return fmt.Errorf("%s: missing schema", path)
	}
	switch s.Type {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			break
		}
		for _, name := range s.Required {
			if _, ok := obj[name]; !ok {
				return fmt.Errorf("%s.%s: missing property", path, name)
			}
		}
		for name, value := range obj {
			child := s.Properties[name]
			if child == nil {
				switch string(s.Additional) {
				case "false":
					return fmt.Errorf("%s.%s: unknown property", path, name)
				case "", "true":
					continue
				default:
					if err := json.Unmarshal(s.Additional, &child); err != nil {
						return err
					}
				}
			}
			if err := c.check(child, value, path+"."+name); err != nil {
				return err
			}
		}
		return nil
	case "array":
		values, ok := v.([]any)
		if !ok {
			break
		}
		for i, entry := range values {
			if err := c.check(s.Items, entry, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case "string":
		if text, ok := v.(string); ok && (s.Const == "" || text == s.Const) {
			return nil
		}
	case "boolean":
		if _, ok := v.(bool); ok {
			return nil
		}
	case "integer":
		if n, ok := v.(json.Number); ok {
			i, err := n.Int64()
			if err == nil && (s.Minimum == nil || i >= *s.Minimum) && (s.Maximum == nil || i <= *s.Maximum) {
				return nil
			}
		}
	}
	return fmt.Errorf("%s: expected %s matching its constraints", path, s.Type)
}
