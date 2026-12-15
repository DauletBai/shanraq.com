package main

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type kit struct{ Name, Label, Sum string }

var kits = []kit{
	{"shanraq-v0.1.0-rc.1-darwin-amd64.zip", "macOS · Intel", "9ced4fb4336f4c6becd2292b70fed3522987f2414bdd923cf4b795c9a994f303"},
	{"shanraq-v0.1.0-rc.1-darwin-arm64.zip", "macOS · Apple silicon", "540ca8057f3782df49250638427b1fb76102d08bf7d5ebc65df0e60090fa4c9e"},
	{"shanraq-v0.1.0-rc.1-linux-amd64.zip", "Linux · x64", "152b3be93d6d4573fb0e1ee716ce0b0f459c1559fce1cb21529d53ef31127674"},
	{"shanraq-v0.1.0-rc.1-linux-arm64.zip", "Linux · ARM64", "f9e22f95f18bc0e67b1d1122f337740d96b52aec707a5662d8588bd3d4da2305"},
	{"shanraq-v0.1.0-rc.1-windows-amd64.zip", "Windows · x64", "cc7b19a6c670e87da8a3f3ad1a54366299f5adf585d5aa1f9fb87d5d1b3acb21"},
	{"shanraq-v0.1.0-rc.1-windows-arm64.zip", "Windows · ARM64", "9478b01050abc8b770487abc789c1b15951056f77e1f81f97b441238c1ede8c4"},
}

// A mirror must contain exactly the expected bytes for every listed kit.
// The directory belongs to the operator and is read-only for the site.
func checkKits(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("SITE_KIT_DIR must be absolute")
	}
	for _, k := range kits {
		f, err := os.Open(filepath.Join(dir, k.Name))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != k.Sum {
			return fmt.Errorf("invalid kit %s", k.Name)
		}
	}
	return nil
}

func (t *traffic) kit(w http.ResponseWriter, r *http.Request) {
	if !sameSite(r) || t.kits == "" {
		http.NotFound(w, r)
		return
	}
	for _, k := range kits {
		if k.Name != r.Header.Get("X-Shanraq-Kit") {
			continue
		}
		f, err := os.Open(filepath.Join(t.kits, k.Name))
		if err != nil {
			http.Error(w, "Unavailable", 503)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			http.Error(w, "Unavailable", 503)
			return
		}
		t.transfer(w, r, f, info.Size(), false)
		return
	}
	http.NotFound(w, r)
}

type receipt struct {
	until                time.Time
	paid, sent, received bool
}

// The serving handler determines the edition after checking entitlement.
// A browser cannot promote a free transfer to a paid one.
func (t *traffic) transfer(w http.ResponseWriter, r *http.Request, src io.Reader, size int64, paid bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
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
	n, err := io.CopyN(w, src, size)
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

func (t *traffic) confirm(w http.ResponseWriter, r *http.Request) {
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
