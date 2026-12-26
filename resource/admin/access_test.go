package admin

import (
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestSectionGrants(t *testing.T) {
	p := &Panel{name: "clients", fields: []Field{{Name: "name"}, {Name: "email"}}}
	s := &Suite{panels: []*Panel{p, {name: "orders", fields: []Field{{Name: "client", Target: "clients"}}}}}
	visible := sectionGrant{Model: "clients", Fields: []string{"name"}, IDs: []string{"9223372036854775807"}}
	full := sectionGrant{Model: "clients", Fields: []string{"name", "email"}, IDs: []string{}, Edit: true}
	for _, tc := range []struct {
		name   string
		ok     bool
		grants []sectionGrant
	}{
		{"closed", true, nil},
		{"explicit", true, []sectionGrant{visible}},
		{"edit", true, []sectionGrant{full}},
		{"duplicate", false, []sectionGrant{visible, full}},
		{"unknown", false, []sectionGrant{{Model: "private", Fields: []string{"name"}, IDs: []string{}}}},
		{"missing IDs", false, []sectionGrant{{Model: "clients", Fields: []string{"name"}}}},
		{"invalid ID", false, []sectionGrant{{Model: "clients", Fields: []string{"name"}, IDs: []string{"0"}}}},
		{"unlisted", false, []sectionGrant{{Model: "clients", Fields: []string{"billing"}, IDs: []string{}}}},
		{"duplicate field", false, []sectionGrant{{Model: "clients", Fields: []string{"name", "name"}, IDs: []string{}}}},
		{"partial write", false, []sectionGrant{{Model: "clients", Fields: []string{"name"}, IDs: []string{}, Edit: true}}},
		{"filtered write", false, []sectionGrant{{Model: "clients", Fields: full.Fields, IDs: []string{"4"}, Edit: true}}},
		{"reference write", false, []sectionGrant{{Model: "orders", Fields: []string{"client"}, IDs: []string{}, Edit: true}}},
	} {
		if got := s.valid(staffPolicy{Sections: tc.grants}); got != tc.ok {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
	if s.valid(staffPolicy{FullRole: true, Sections: []sectionGrant{visible}}) {
		t.Error("mixed grants")
	}
	p.flow = &Workflow{}
	if s.valid(staffPolicy{Sections: []sectionGrant{full}}) {
		t.Error("workflow edit")
	}
}

func TestScopedPage(t *testing.T) {
	view := &Panel{name: "clients", fields: []Field{{Name: "name"}}, grant: &sectionGrant{IDs: []string{"9223372036854775807"}}}
	for _, raw := range []string{"sort=email", "field=email&value=x"} {
		if _, _, ok := view.query(raw); ok {
			t.Fatal(raw)
		}
	}
	q, args, ok := view.query("q=secret&page=2")
	if !ok || strings.Contains(q, "email") || strings.Contains(q, "secret") || !strings.Contains(q, "id=ANY($2::bigint[])") || len(args) != 3 || args[1] != "{9223372036854775807}" || args[2] != "secret" {
		t.Fatal(q, args)
	}
	data := []byte(`[{"id":9223372036854775807,"name":"Public","email":"hidden@example.com","new_column":"secret"}]`)
	w := web.NewResponse("test")
	view.sendPage(w, data, []string{"3"}, false)
	if w.Code != 200 || strings.Contains(w.Body.String(), "hidden") || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), "Public") || !strings.Contains(w.Body.String(), "9223372036854775807") {
		t.Fatal(w.Body.String())
	}
	w = web.NewResponse("test")
	view.sendPage(w, data, []string{"3"}, true)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
