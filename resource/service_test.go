package resource_test

import (
	"context"
	"strings"
	"testing"

	shnrq "shanraq.com"
	"shanraq.com/resource"
	"shanraq.com/validation"
)

func TestServicePermissionsAndRules(t *testing.T) {
	db := resource.NewMemory(build)
	decoded := 0
	decode := func(in shnrq.Input) (input, shnrq.Reply) {
		decoded++
		var v input
		if in.Decode(&v) != nil {
			return v, shnrq.Problem(400, "invalid_input", nil)
		}
		return v, shnrq.Reply{}
	}
	roles := map[string]string{"a": "writer", "b": "reader"}
	grants := map[string][]resource.Operation{"writer": {resource.Create, resource.Replace, resource.Delete}, "reader": {resource.Get, resource.List}}
	policy := resource.ByRole(func(ctx context.Context, sub string) string { return roles[sub] }, grants)
	grants["reader"][0] = resource.Delete
	s := resource.NewService(db, decode, policy, validation.For("name", func(v input) string { return v.Name }, validation.Required, validation.MaxLength(3)))
	if len(s.Routes("/books")) != 5 {
		t.Fatal("incomplete routes")
	}
	a := s.Actions()
	call := func(fn shnrq.Action, sub, id, body string, status int) string {
		t.Helper()
		r := fn(t.Context(), shnrq.Input{Subject: sub, Param: []byte(id), Body: []byte(body), Method: "GET"})
		if r.Status != status {
			t.Fatalf("got %d %s, want %d", r.Status, r.Body, status)
		}
		return string(r.Body)
	}
	call(a.Create, "", "", "bad", 401)
	call(a.Create, "b", "", "bad", 403)
	call(a.Get, "unknown", "1", "", 403)
	call(a.List, "a", "", "", 403)
	call(resource.NewService(db, decode, nil).Actions().Create, "a", "", "", 403)
	if decoded != 0 {
		t.Fatal("denied request decoded")
	}
	call(a.Create, "a", "", "bad", 400)
	if !strings.Contains(call(a.Create, "a", "", `{"name":"long"}`, 422), `"name":"too_long"`) {
		t.Fatal("missing field error")
	}
	call(a.Create, "a", "", `{"name":"tea"}`, 201)
	call(a.Replace, "a", "1", `{"name":" "}`, 422)
	call(a.Replace, "b", "1", `{"name":"x"}`, 403)
	call(a.Delete, "b", "1", "", 403)
	if !strings.Contains(call(a.Get, "b", "1", "", 200), "tea") {
		t.Fatal("rejected write changed record")
	}
	call(a.List, "b", "", "", 200)
	call(a.Replace, "a", "1", `{"name":"Қаз"}`, 200)
	delete(roles, "b")
	call(a.Get, "b", "1", "", 403)
	call(a.Delete, "a", "1", "", 204)
}

func TestServiceItemScope(t *testing.T) {
	db := resource.NewMemory(build)
	var ids []int64
	s := resource.NewService(db, nil, func(ctx context.Context, sub string, op resource.Operation, id int64) bool {
		ids = append(ids, id)
		return op == resource.Get && id == 2
	})
	get := s.Actions().Get
	for id, want := range map[string]int{"1": 403, "2": 404, "0": 400, "": 400, "+2": 400, "02": 400, "-2": 400, "9223372036854775808": 400} {
		if r := get(t.Context(), shnrq.Input{Subject: "member", Param: []byte(id)}); r.Status != want {
			t.Fatal(id, r.Status)
		}
	}
	if len(ids) != 2 {
		t.Fatal(ids)
	}
}
