package notification

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	shnrq "shanraq.com"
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

// Routes exposes a private inbox. The authenticated subject must be the
// recipient's username. No endpoint accepts a recipient from the client.
func Routes(inbox Inbox) []shnrq.Endpoint {
	list := func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		if in.Subject == "" {
			return shnrq.JSON(401, "unauthorized")
		}
		var before int64
		if len(in.Query) > 0 {
			values := in.Query["before"]
			if len(in.Query) != 1 || len(values) != 1 {
				return shnrq.JSON(400, "invalid_cursor")
			}
			n, err := strconv.ParseInt(values[0], 10, 64)
			if err != nil || n <= 0 {
				return shnrq.JSON(400, "invalid_cursor")
			}
			before = n
		}
		items, err := inbox.List(ctx, in.Subject, before)
		if err != nil {
			return shnrq.JSON(503, "unavailable")
		}
		return shnrq.JSON(200, items)
	}
	mark := func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		if in.Subject == "" {
			return shnrq.JSON(401, "unauthorized")
		}
		var body *struct{}
		if len(in.Query) != 0 || in.Decode(&body) != nil || body == nil {
			return shnrq.JSON(400, "invalid_request")
		}
		id, err := strconv.ParseInt(string(in.Param), 10, 64)
		if err != nil || id <= 0 {
			return shnrq.JSON(404, "notification_not_found")
		}
		err = inbox.MarkRead(ctx, in.Subject, id)
		if errors.Is(err, ErrNotFound) {
			return shnrq.JSON(404, "notification_not_found")
		}
		if err != nil {
			return shnrq.JSON(503, "unavailable")
		}
		return shnrq.Reply{Status: 204}
	}
	return []shnrq.Endpoint{
		{Method: "GET", Path: "/notifications", Handle: list},
		{Method: "PUT", Path: "/notifications/read/{id}", Handle: mark},
	}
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
