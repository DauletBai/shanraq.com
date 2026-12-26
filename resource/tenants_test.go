package resource_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/internal/jettest"
	"shanraq.com/resource"
	"shanraq.com/validation"
)

func tenantBooks() resource.Service[record, input] {
	return resource.NewService(resource.NewMemory(build), func(in shnrq.Input) (input, shnrq.Reply) {
		var v input
		if in.Decode(&v) != nil {
			return v, shnrq.Problem(400, "invalid_input", nil)
		}
		return v, shnrq.Reply{}
	}, func(_ context.Context, subject string, op resource.Operation, _ int64) bool {
		return subject != "reader" || op == resource.List || op == resource.Get
	}, validation.For("name", func(v input) string { return v.Name }, validation.Required))
}

func TestTenantIsolation(t *testing.T) {
	members := map[string]string{"alice": "north", "bob": "south", "reader": "north", "unknown": "west"}
	registry := map[string]resource.Service[record, input]{"north": tenantBooks(), "south": tenantBooks(), "": tenantBooks()}
	var events []resource.AuditEvent
	set := resource.TenantServices[record, input]{
		Services: registry,
		Resolve: func(ctx context.Context, sub string) (string, error) {
			if sub == "offline" {
				return "north", errors.New("private error")
			}
			if sub == "" {
				t.Fatal("anonymous lookup")
			}
			return members[sub], nil
		},
		Audit: func(e resource.AuditEvent) { events = append(events, e) },
	}
	a := set.Actions()
	clear(registry)
	call := func(action shnrq.Action, op resource.Operation, sub, id, body string, want int) string {
		t.Helper()
		before := len(events)
		reply := action(t.Context(), shnrq.Input{ID: "req", Subject: sub, Param: []byte(id), Body: []byte(body)})
		if reply.Status != want || strings.Contains(string(reply.Body), "private error") {
			t.Fatalf("%s %s: %d %s", sub, op, reply.Status, reply.Body)
		}
		expected := resource.AuditEvent{RequestID: "req", Subject: sub, Operation: op, Status: want}
		if id == "1" {
			expected.TargetID = 1
		}
		if name := members[sub]; name == "north" || name == "south" {
			expected.Tenant = name
		}
		if len(events) != before+1 || events[before] != expected {
			t.Fatalf("audit %v, want %v", events[before:], expected)
		}
		return string(reply.Body)
	}
	call(a.Create, resource.Create, "", "", "bad", 401)
	call(a.Create, resource.Create, "unknown", "", "bad", 403)
	call(a.Create, resource.Create, "stranger", "", "bad", 403)
	call(a.Create, resource.Create, "offline", "", "bad", 503)
	call(a.Create, resource.Create, "reader", "", "bad", 403)
	call(a.Create, resource.Create, "alice", "", `{"name":""}`, 422)
	call(a.Create, resource.Create, "alice", "", `{"name":"tea"}`, 201)
	call(a.Create, resource.Create, "bob", "", `{"name":"coffee"}`, 201)
	call(a.Get, resource.Get, "alice", "01", "", 400)
	call(a.Replace, resource.Replace, "alice", "1", `{"name":"milk"}`, 200)
	if got := call(a.List, resource.List, "reader", "", "", 200); !strings.Contains(got, "milk") || strings.Contains(got, "coffee") {
		t.Fatal(got)
	}
	call(a.Delete, resource.Delete, "alice", "1", "", 204)
	call(a.Get, resource.Get, "alice", "1", "", 404)
	if got := call(a.Get, resource.Get, "bob", "1", "", 200); !strings.Contains(got, "coffee") {
		t.Fatal(got)
	}
	delete(members, "bob")
	call(a.Get, resource.Get, "bob", "1", "", 403)
}

func TestTenantFailsClosed(t *testing.T) {
	var set resource.TenantServices[record, input]
	in := shnrq.Input{Subject: "valid"}
	if r := set.Actions().List(t.Context(), in); r.Status != 403 {
		t.Fatal(r)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	set.Services = map[string]resource.Service[record, input]{"north": tenantBooks()}
	set.Resolve = func(context.Context, string) (string, error) { cancel(); return "north", nil }
	if r := set.Actions().List(ctx, in); r.Status != 503 {
		t.Fatal(r)
	}
}

func TestTenantKeepAlive(t *testing.T) {
	events := make(chan resource.AuditEvent, 4)
	services := resource.TenantServices[record, input]{
		Services: map[string]resource.Service[record, input]{"a": tenantBooks(), "b": tenantBooks()},
		Resolve:  func(_ context.Context, sub string) (string, error) { return sub, nil },
		Audit:    func(e resource.AuditEvent) { events <- e },
	}
	routes := services.Routes("/books")
	if len(routes) != 5 {
		t.Fatal(routes)
	}
	server, err := shnrq.New(shnrq.Config{Host: "example.test", Authenticate: func(_ context.Context, token string) (string, bool) {
		who, ok := map[string]string{"key1": "a", "key2": "b"}[token]
		return who, ok
	}}, routes)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	defer server.Close()
	go server.Serve(ln)
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	post := `{"name":"private"}`
	for _, step := range []struct {
		method, path, key string
		status            int
		tenant            string
	}{
		{"POST", "/books", "key1", 201, "a"},
		{"GET", "/books/1", "key2", 404, "b"},
		{"HEAD", "/books/1", "key1", 200, "a"},
		{"GET", "/books", "key2", 200, "b"},
	} {
		extra := ""
		if step.method == "POST" {
			extra = fmt.Sprintf("Content-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(post), post)
		} else {
			extra = "\r\n"
		}
		if _, err := fmt.Fprintf(c, "%s %s HTTP/1.1\r\nHost: example.test\r\nAuthorization: Bearer %s\r\n%s", step.method, step.path, step.key, extra); err != nil {
			t.Fatal(err)
		}
		_, body := jettest.Read(t, br, step.method, step.status)
		if step.tenant == "b" && strings.Contains(body, "private") {
			t.Fatal(body)
		}
		select {
		case e := <-events:
			if e.RequestID == "" || e.Tenant != step.tenant || e.Subject != step.tenant || e.Status != step.status || step.method == "HEAD" && e.Operation != resource.Get {
				t.Fatal(e)
			}
		default:
			t.Fatal("missing audit event")
		}
	}
}

func TestConcurrentTenantActions(t *testing.T) {
	set := resource.TenantServices[record, input]{Services: map[string]resource.Service[record, input]{"a": tenantBooks(), "b": tenantBooks()},
		Resolve: func(_ context.Context, s string) (string, error) { return s, nil }}
	a := set.Actions()
	var wg sync.WaitGroup
	for _, name := range []string{"a", "b"} {
		in := shnrq.Input{Subject: name, Body: []byte(`{"name":"` + name + `"}`)}
		for range 16 {
			wg.Go(func() {
				if r := a.Create(t.Context(), in); r.Status != 201 {
					t.Errorf("create: %v", r.Status)
				}
			})
		}
	}
	wg.Wait()
	for _, name := range []string{"a", "b"} {
		r := a.List(t.Context(), shnrq.Input{Subject: name})
		if r.Status != 200 || strings.Count(string(r.Body), `"name":"`+name+`"`) != 16 || strings.Count(string(r.Body), `"id":`) != 16 {
			t.Fatal(string(r.Body))
		}
	}
}
