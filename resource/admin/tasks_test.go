package admin

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"shanraq.com/queue"
)

func TestTasks(t *testing.T) {
	p := Panel{name: "orders"}
	if err := p.RunTasks(t.Context()); err == nil {
		t.Fatal("empty worker started")
	}
	handle := func(context.Context, *sql.DB, queue.Delivery) error { return nil }
	tasks := []Task{{Name: "count", Handle: handle}}
	if err := p.Tasks(tasks...); err != nil {
		t.Fatal(err)
	}
	tasks[0].Name = "changed"
	for _, bad := range []Task{
		{Name: "duplicate", Handle: handle},
		{Name: "bad.name", Handle: handle},
		{Name: "no_handler"},
		{Name: "rapid", Every: time.Second, Handle: handle},
		{Name: "invalid", Every: -time.Minute, Handle: handle},
		{Name: "limit", MaxAttempts: 101, Handle: handle},
	} {
		if err := p.Tasks(Task{Name: "duplicate", Handle: handle}, bad); err == nil {
			t.Errorf("accepted %v", bad.Name)
		}
	}
	if len(p.tasks) != 1 || p.tasks[0].Name != "count" || p.tasks[0].MaxAttempts != 5 || tasks[0].MaxAttempts != 0 {
		t.Fatal("task configuration mutated")
	}
}
