package admin

import (
	"database/sql"
	"testing"

	"shanraq.com/auth"
	"shanraq.com/resource"
)

func TestUninitializedSuiteRejectsSetup(t *testing.T) {
	var s Suite
	ctx := t.Context()
	var cfg auth.OpenIDConfig
	if err := s.InstallAccess(ctx); err == nil {
		t.Fatal("installed empty suite")
	}
	if err := s.Bootstrap(ctx, "owner", "test"); err == nil {
		t.Fatal("created owner without panels")
	}
	if _, err := s.ServeWorkspace(ctx); err == nil {
		t.Fatal("served empty workspace")
	}
	if _, err := s.ServeWithDirectory(ctx, cfg); err == nil {
		t.Fatal("served empty directory")
	}
	if err := s.SyncDirectory(ctx, cfg, DirectoryBatch{}); err == nil {
		t.Fatal("synced empty directory")
	}
}

func TestWorkflowTaskBinding(t *testing.T) {
	fields := []Field{{Name: "status", Kind: "enum", Options: []string{"draft", "sent"}}}
	flow := Workflow{Field: "status", Initial: "draft", Rules: []Transition{{From: "draft", To: "sent"}}}
	if err := CheckWorkflow(fields, nil, flow); err != nil {
		t.Fatal(err)
	}
	if err := CheckWorkflow(fields, []Field{{Name: "bad-name"}}, flow); err == nil {
		t.Fatal("invalid relation accepted")
	}
	flow.OnApplied = "notify"
	if err := CheckWorkflow(fields, nil, flow); err == nil {
		t.Fatal("unregistered task accepted")
	}
	panel := Panel{fields: fields, tasks: []Task{{Name: "notify"}}}
	if err := panel.Workflow(flow); err != nil {
		t.Fatal(err)
	}
	if err := panel.Tasks(); err == nil || len(panel.tasks) != 1 {
		t.Fatal("removed task from a live workflow")
	}
}

func TestMissingIdentityAndInvalidPanel(t *testing.T) {
	if policy(t.Context(), "unknown", resource.Get, 1) {
		t.Fatal("unauthenticated read")
	}
	if _, err := NewPanel[int](nil, nil, "", nil, nil, nil); err == nil {
		t.Fatal("invalid panel accepted")
	}
	panel := &Panel{name: "orders", db: new(sql.DB), tasks: []Task{{Name: "notify"}}}
	if _, err := NewSuite("desk", panel); err == nil {
		t.Fatal("background worker accepted in suite")
	}
}
