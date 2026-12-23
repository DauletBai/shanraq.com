package main

import (
	"crypto/rand"
	"io"
	"time"

	"shanraq.com/jethttp/web"
)

type receipt struct {
	until                time.Time
	paid, sent, received bool
}

// The serving handler determines the edition after checking entitlement.
// A browser cannot promote a free transfer to a paid one.
func (t *traffic) transfer(w *web.Response, r *web.Request, src io.Reader, size int64, paid bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/zip")

	var key string
	if eligible(r) && size > 0 {
		now := time.Now()
		t.mu.Lock()
		if t.pending == nil {
			t.pending = make(map[string]*receipt)
		}
		if len(t.pending) >= 1024 {
			for k, p := range t.pending {
				if !p.until.After(now) {
					delete(t.pending, k)
				}
			}
		}
		if len(t.pending) < 1024 {
			key = rand.Text()
			t.pending[key] = &receipt{paid: paid, until: now.Add(10 * time.Minute)}
			w.Header().Set("X-Shanraq-Receipt", key)
		}
		t.mu.Unlock()
	}
	n, err := w.Stream(src, size)
	if key != "" {
		t.mu.Lock()
		defer t.mu.Unlock()
		if err != nil || n != size {
			delete(t.pending, key)
			return
		}
		t.mark(key, true)
	}
}

func (t *traffic) confirm(w *web.Response, r *web.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if sameSite(r) && eligible(r) {
		t.mu.Lock()
		t.mark(r.Header.Get("X-Shanraq-Receipt"), false)
		t.mu.Unlock()
	}
	w.WriteHeader(204)
}

// Both events are required, in either order. Consume the receipt once.
func (t *traffic) mark(key string, sent bool) {
	p := t.pending[key]
	if p == nil {
		return
	}
	if !p.until.After(time.Now()) {
		delete(t.pending, key)
		return
	}
	if sent {
		p.sent = true
	} else {
		p.received = true
	}
	if !p.sent || !p.received {
		return
	}
	delete(t.pending, key)
	if p.paid {
		t.current().Paid++
	} else {
		t.current().Free++
	}
}
