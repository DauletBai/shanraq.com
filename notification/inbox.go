package notification

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"shanraq.com"
	"shanraq.com/auth"
)

// Item contains only the text intended for the signed-in recipient.
type Item struct {
	ID      int64      `json:"id,string"`
	Subject string     `json:"subject"`
	Text    string     `json:"text"`
	Created time.Time  `json:"created_at"`
	Read    *time.Time `json:"read_at"`
}

// Page is ordered newest first. Pass Next as the next request's before cursor.
type Page struct {
	Items []Item `json:"items"`
	Next  int64  `json:"next,string,omitzero"`
}

func page(items []Item) Page {
	if len(items) > 20 {
		return Page{items[:20], items[19].ID}
	}
	return Page{Items: items}
}

var ErrNotFound = errors.New("notification: item not found")

// Inbox stores one record per recipient and delivery key.
type Inbox interface {
	List(ctx context.Context, username string, before int64) (Page, error)
	MarkRead(ctx context.Context, username string, id int64) error
	put(ctx context.Context, username, key string, item Item) (bool, error)
	sent(ctx context.Context, username, key string) error
}

// Register exposes only the signed-in user's inbox. Publishing is server-side.
func Register(mux shanraq.Registrar, sessions *auth.Sessions, inbox Inbox) {
	mux.Handle("GET /notifications", sessions.Require()(shanraq.JSON(200, func(r *http.Request) (Page, error) {
		user, _ := auth.Current(r.Context())
		var before int64
		if v := r.URL.Query().Get("before"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n <= 0 {
				return Page{}, &shanraq.Problem{Status: 400, Code: "invalid_cursor"}
			}
			before = n
		}
		return inbox.List(r.Context(), user.Username, before)
	})))
	mux.Handle("POST /notifications/{id}/read", sessions.Require()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := auth.Current(r.Context())
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err == nil && id > 0 {
			err = inbox.MarkRead(r.Context(), user.Username, id)
		} else {
			err = ErrNotFound
		}
		if errors.Is(err, ErrNotFound) {
			err = &shanraq.Problem{Status: 404, Code: "notification_not_found"}
		}
		if err != nil {
			shanraq.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})))
}

type entry struct {
	Item
	key     string
	emailed bool
}

type memoryInbox struct {
	mu    sync.Mutex
	next  int64
	users map[string][]entry
}

// NewMemoryInbox keeps messages in one process for tests and development.
func NewMemoryInbox() Inbox { return &memoryInbox{users: make(map[string][]entry)} }

func (m *memoryInbox) put(_ context.Context, name, key string, item Item) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.users[name] {
		if v.key == key {
			return !v.emailed, nil
		}
	}
	m.next++
	item.ID = m.next
	item.Created = time.Now().UTC()
	m.users[name] = append(m.users[name], entry{Item: item, key: key})
	return true, nil
}

func (m *memoryInbox) sent(_ context.Context, name, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, v := range m.users[name] {
		if v.key == key {
			m.users[name][i].emailed = true
			return nil
		}
	}
	return ErrNotFound
}

func (m *memoryInbox) List(_ context.Context, name string, before int64) (Page, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	records := m.users[name]
	var items []Item
	for i := len(records) - 1; i >= 0 && len(items) < 21; i-- {
		item := records[i].Item
		if before > 0 && item.ID >= before {
			continue
		}
		if item.Read != nil {
			stamp := *item.Read
			item.Read = &stamp
		}
		items = append(items, item)
	}
	return page(items), nil
}

func (m *memoryInbox) MarkRead(_ context.Context, name string, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, v := range m.users[name] {
		if v.ID == id {
			if v.Read == nil {
				stamp := time.Now().UTC()
				m.users[name][i].Read = &stamp
			}
			return nil
		}
	}
	return ErrNotFound
}
