package notification

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"shanraq.com/auth"
	"shanraq.com/mail"
	"shanraq.com/queue"
	"shanraq.com/scheduler"
)

type capture struct {
	d   queue.Delivery
	key string
}

func (c *capture) ExecContext(_ context.Context, _ string, args ...any) (sql.Result, error) {
	c.d = queue.Delivery{ID: 123, Kind: args[0].(string), Payload: []byte(args[1].(string)), Attempt: 1}
	c.key = args[2].(string)
	return driver.RowsAffected(1), nil
}

func TestRetry(t *testing.T) {
	ctx := t.Context()
	m := Message{Username: "sam", Key: "event:1", Email: true, Content: mail.Content{Subject: "Ready", Text: "A report", HTML: "<b>A report</b>"}}
	job, err := m.Job()
	if err != nil {
		t.Fatal(err)
	}
	db := new(capture)
	if _, err = queue.Enqueue(ctx, db, job); err != nil || db.key == "" {
		t.Fatal(err)
	}
	m.Username = "other"
	other, _ := m.Job()
	if other.Key == job.Key {
		t.Fatal("shared recipient key")
	}
	addr := "sam@example.test"
	attempts := 0
	svc := Service{Inbox: NewMemoryInbox(), Address: func(_ context.Context, name string) (string, error) {
		if name != "sam" {
			t.Fatal(name)
		}
		return addr, nil
	}, SendMail: func(_ context.Context, message mail.Message) error {
		attempts++
		if message.To != addr || message.HTML != m.Content.HTML {
			t.Fatal("wrong recipient or content")
		}
		if attempts == 1 {
			return errors.New("failed to send to " + addr)
		}
		return nil
	}}
	if err = svc.Handle(ctx, db.d); err == nil || strings.Contains(err.Error(), addr) {
		t.Fatal("mail failure should retry without leaking addresses")
	}
	p, _ := svc.Inbox.List(ctx, "sam", 0)
	if len(p.Items) != 1 {
		t.Fatal(p)
	}
	if err = svc.Inbox.MarkRead(ctx, "sam", p.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	addr = "updated@example.test"
	for range 2 {
		db.d.Attempt++
		if err = svc.Handle(ctx, db.d); err != nil {
			t.Fatal(err)
		}
	}
	p, _ = svc.Inbox.List(ctx, "sam", 0)
	if attempts != 2 || len(p.Items) != 1 || p.Items[0].Read == nil {
		t.Fatal("retry duplicated records")
	}
	addr = ""
	m.Username = "sam"
	m.Key = ""
	job, err = m.Job()
	if err != nil {
		t.Fatal(err)
	}
	if err = scheduler.Tick(ctx, db, time.Now(), scheduler.Task{Name: "daily", Every: 24 * time.Hour, Job: job}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(db.key, "schedule:daily:") {
		t.Fatal("missing scheduler key")
	}
	for _, id := range []int64{4, 4, 5} {
		db.d.ID = id
		if err = svc.Handle(ctx, db.d); err != nil {
			t.Fatal(err)
		}
	}
	p, _ = svc.Inbox.List(ctx, "sam", 0)
	if attempts != 2 || len(p.Items) != 3 {
		t.Fatal("scheduled slots or unverified recipient")
	}
}

func TestInboxPagination(t *testing.T) {
	ctx := t.Context()
	s := Service{Inbox: NewMemoryInbox()}
	var wg sync.WaitGroup
	for i := range 45 {
		wg.Go(func() {
			m := Message{Username: "sam", Key: fmt.Sprint(i), Content: mail.Content{Subject: "Report", Text: "Ready"}}
			for range 2 {
				if err := s.Deliver(ctx, m); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	var before int64
	for _, n := range []int{20, 20, 5} {
		p, err := s.Inbox.List(ctx, "sam", before)
		if err != nil || len(p.Items) != n || before != 0 && p.Items[0].ID >= before {
			t.Fatal("bad page")
		}
		before = p.Next
	}
	if before != 0 {
		t.Fatal("expected end of list")
	}
}

func TestPrivateInbox(t *testing.T) {
	ctx := t.Context()
	sessions, err := auth.NewSessions(auth.NewMemoryStore(), auth.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = sessions.CreateUser(ctx, "sam", "example passphrase"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	sessions.Register(mux)
	s := Service{Inbox: NewMemoryInbox()}
	Register(mux, sessions, s.Inbox)
	for _, name := range []string{"bob", "sam"} {
		if err = s.Deliver(ctx, Message{Username: name, Key: "welcome", Content: mail.Content{Subject: name, Text: "Hi"}}); err != nil {
			t.Fatal(err)
		}
	}
	var cookie *http.Cookie
	do := func(method, path string, header bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(`{"username":"sam","password":"example passphrase"}`))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		if header {
			r.Header.Set("X-Shanraq-Request", "1")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
		return w
	}
	do("GET", "/notifications", false, 401)
	cookie = do("POST", "/auth/login", true, 204).Result().Cookies()[0]
	w := do("GET", "/notifications?username=bob", false, 200)
	var p Page
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || len(p.Items) != 1 || p.Items[0].Subject != "sam" || p.Items[0].Read != nil {
		t.Fatal(w.Body.String())
	}
	do("GET", "/notifications?before=-1", false, 400)
	do("POST", "/notifications/2/read", false, 403)
	do("POST", "/notifications/1/read", true, 404)
	for range 2 {
		do("POST", "/notifications/2/read", true, 204)
	}
	p, _ = s.Inbox.List(ctx, "sam", 0)
	if p.Items[0].Read == nil {
		t.Fatal("unread")
	}
}
