package apitest

import "testing"

func TestSchemaDrift(t *testing.T) {
	c := Parse(t, []byte(`{"paths":{},"components":{"schemas":{"Page":{"type":"array","items":{"$ref":"#/components/schemas/Model"}},"Model":{"type":"object","required":["id","active"],"additionalProperties":false,"properties":{"id":{"type":"integer","minimum":1},"active":{"type":"boolean"}}}}}}`))
	s := c.Components.Schemas["Page"]
	if err := c.validate(s, []byte(`[{"id":9223372036854775807,"active":false}]`)); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`[{"id":1,"id":2,"active":false}]`, `[{"id":1}]`, `[{"id":0,"active":true}]`, `[{"id":1,"active":true,"extra":1}]`, `[{"id":2,"active":null}]`, `[{"id":9223372036854775808,"active":false}]`, `[{"id":"1","active":true}]`, `null`, `[] []`} {
		if c.validate(s, []byte(body)) == nil {
			t.Errorf("accepted %s", body)
		}
	}
}
