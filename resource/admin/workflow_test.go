package admin

import "testing"

func TestWorkflowGraph(t *testing.T) {
	status := Field{Name: "status", Kind: "enum", Options: []string{"draft", "sent", "done", "hold"}}
	panel := Panel{fields: []Field{status}}
	draft := Transition{From: "draft", To: "sent", Approval: true}
	submit := Transition{From: "sent", To: "done"}
	for _, rules := range [][]Transition{
		nil, {draft, draft}, {draft, {From: "draft", To: "sent"}}, {submit},
		{draft, {From: "sent", To: "missing"}}, {draft, {From: "sent", To: "sent"}},
		{draft, {From: "hold", To: "done"}},
	} {
		if panel.Workflow(Workflow{Field: "status", Initial: "draft", Rules: rules}) == nil {
			t.Fatal("invalid rules", rules)
		}
	}
	w := Workflow{Field: "status", Initial: "draft", Rules: []Transition{submit, draft}}
	for _, bad := range []Field{{Name: "status", Kind: "string", Options: status.Options}, {Name: "status", Kind: "enum", Nullable: true, Options: status.Options}} {
		panel.fields = []Field{bad}
		if panel.Workflow(w) == nil {
			t.Fatal(bad)
		}
	}
	panel.fields = []Field{status}
	if err := panel.Workflow(w); err != nil {
		t.Fatal(err)
	}
	w.Rules[1].Approval = false
	if rule, ok := panel.flow.rule("draft", "sent"); !ok || !rule.Approval {
		t.Fatal("rules mutated")
	}
	if err := panel.Workspace("", []Field{{Name: "tags", Kind: "many", Target: "tags"}}); err == nil {
		t.Fatal("join table admitted")
	}
	if _, ok := panel.flow.rule("done", "sent"); ok {
		t.Fatal("implicit reverse edge")
	}
}

func TestWorkflowBusinessFields(t *testing.T) {
	status := Field{Name: "status", Kind: "enum", Options: []string{"draft", "done"}}
	ref := Field{Name: "code", Kind: "string"}
	customer := Field{Name: "client", Kind: "ref", Target: "customers"}
	w := Workflow{Field: "status", Initial: "draft", Rules: []Transition{{From: "draft", To: "done"}}, Reference: "code", CustomerField: "client", Notify: true}
	for _, bad := range []Field{
		{Name: "client", Kind: "ref", Target: "users"},
		{Name: "client", Kind: "one", Target: "customers"},
		{Name: "client", Kind: "ref", Target: "customers", Nullable: true},
	} {
		p := Panel{name: "orders", fields: []Field{status, ref, bad}}
		if p.Workflow(w) == nil {
			t.Fatal("invalid customer field", bad)
		}
	}
	p := Panel{name: "orders", fields: []Field{status, customer}}
	if p.Workflow(w) == nil {
		t.Fatal("missing reference")
	}
	p.fields = append(p.fields, ref)
	if err := p.Workflow(w); err != nil {
		t.Fatal(err)
	}
}
