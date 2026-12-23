package resource_test

import (
	"testing"

	shnrq "shanraq.com"
	"shanraq.com/resource"
)

type input struct {
	Name string `json:"name"`
}
type record struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func build(id int64, in input) record { return record{id, in.Name} }

func TestRoutes(t *testing.T) {
	db := resource.NewMemory(build)
	routes := resource.Routes("/items", db, func(in shnrq.Input) (input, shnrq.Reply) {
		var data input
		if in.Decode(&data) != nil || data.Name == "" {
			return data, shnrq.JSON(422, "missing name")
		}
		return data, shnrq.Reply{}
	})
	actions := map[string]shnrq.Action{}
	for _, r := range routes {
		actions[r.Method+" "+r.Path] = r.Handle
	}
	for _, step := range []struct {
		method, body string
		status       int
	}{
		{"POST /items", "{}", 422},
		{"POST /items", `{"name":"tea"}`, 201},
		{"GET /items", "", 200},
		{"GET /items/{id}", "", 200},
		{"PUT /items/{id}", `{"name":"coffee"}`, 200},
		{"DELETE /items/{id}", "", 204},
		{"GET /items/{id}", "", 404},
	} {
		fn := actions[step.method]
		if fn == nil {
			t.Fatal(step.method)
		}
		out := fn(t.Context(), shnrq.Input{Body: []byte(step.body), Param: []byte("1")})
		if out.Status != step.status {
			t.Fatalf("%s: got %d, want %d", step.method, out.Status, step.status)
		}
	}
}
