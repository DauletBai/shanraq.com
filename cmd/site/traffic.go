package main

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"shanraq.com/observe"
)

// Keep only aggregate counts for known pages. Never retain a request, query,
// referrer, client address or registration in the exported file.
type hour struct {
	Start      int64
	Dimensions map[string]int `json:",omitempty"`
	Pages      map[string]int
	Demos      map[string]int
	Latency    [9]int
	Browsers   []byte
	Free, Paid int
}
type trafficReport struct {
	Days                         []dailyTotal
	Version                      int
	Revision                     string
	Started, Updated             time.Time
	Hours                        []hour
	HTTP                         observe.Snapshot
	Visitors24, Visitors168      int
	FreeAvailable, PaidAvailable bool
	Waitlist                     int
	Platforms, Uses              map[string]int
}
type traffic struct {
	days       []dailyTotal
	countries  countries
	production bool
	mu         sync.Mutex
	hours      [168]hour
	file       string
	started    time.Time
	revision   string
	kits       string
	pending    map[string]*receipt
}

func openTraffic(dir string) (*traffic, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(dir) || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("SITE_STATS_DIR must be a private absolute directory")
	}
	t := &traffic{file: filepath.Join(dir, "traffic.json"), started: time.Now().UTC()}
	if b, ok := debug.ReadBuildInfo(); ok {
		for _, v := range b.Settings {
			if v.Key == "vcs.revision" {
				t.revision = v.Value
			}
		}
	}
	b, err := os.ReadFile(t.file)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	var saved trafficReport
	if json.Unmarshal(b, &saved) != nil || (saved.Version != 1 && saved.Version != 2) {
		return nil, errors.New("invalid traffic snapshot")
	}
	// A v1 request count is not a confirmed browser view.
	if saved.Version == 1 {
		return t, nil
	}
	t.days = saved.Days
	for _, h := range saved.Hours {
		if len(h.Browsers) != 0 && len(h.Browsers) != bitmapSize {
			return nil, errors.New("invalid audience bitmap")
		}
		if h.Start > 0 && h.Pages != nil && h.Demos != nil {
			t.hours[h.Start%168] = h
		}
	}
	return t, nil
}

var destinations = map[string]string{"/go/studio": "", "/go/ai": "ai", "/go/admin": "admin"}

func demoRedirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "https://studio.shanraq.com/"+destinations[r.URL.Path], http.StatusFound)
}
func (t *traffic) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch path {
		case "/_kit":
			t.kit(w, r)
			return
		case "/_view":
			t.view(w, r)
			return
		case "/_received":
			t.confirm(w, r)
			return
		}
		_, demo := destinations[path]
		if r.Method != http.MethodGet || (!publicPage(path) && !demo) || r.URL.Query().Get("go-get") == "1" || !eligible(r) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		duration := time.Since(start)
		t.mu.Lock()
		defer t.mu.Unlock()
		h := t.current()
		if demo {
			h.Demos[path]++
			return
		}
		i := 0
		for i < 8 && duration > time.Millisecond<<i {
			i++
		}
		h.Latency[i]++
	})
}

// One writer rotates a private snapshot. File I/O stays outside request locks.
func (t *traffic) flush(m *observe.Monitor, list *waitlist) error {
	now := time.Now().UTC()
	s := trafficReport{Version: 2, FreeAvailable: t.kits != "", Revision: t.revision, Updated: now, Started: t.started, HTTP: m.Snapshot(), Platforms: map[string]int{}, Uses: map[string]int{}}
	list.mu.Lock()
	if list.path == "" {
		s.Waitlist = -1
	} else {
		for _, e := range list.entries {
			if !e.Joined.Add(lifetime).After(now) {
				continue
			}
			s.Waitlist++
			switch e.Platform {
			case "macOS", "Windows", "Linux":
				s.Platforms[e.Platform]++
			default:
				s.Platforms["Other"]++
			}
			switch e.Use {
			case "client", "personal", "team":
				s.Uses[e.Use]++
			default:
				s.Uses["Other"]++
			}
		}
	}
	list.mu.Unlock()
	t.mu.Lock()
	t.current()
	for _, h := range t.hours {
		if age := now.Unix()/3600 - h.Start; age >= 0 && age < 168 {
			h.Browsers = slices.Clone(h.Browsers)
			h.Pages = maps.Clone(h.Pages)
			h.Dimensions = maps.Clone(h.Dimensions)
			h.Demos = maps.Clone(h.Demos)
			s.Hours = append(s.Hours, h)
		}
	}
	t.mu.Unlock()
	t.days = dailyHistory(t.days, s.Hours, now.Unix()/3600)
	s.Days = t.days
	s.Visitors24 = audience(s.Hours, now.Unix()/3600, 24)
	s.Visitors168 = audience(s.Hours, now.Unix()/3600, 168)
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(t.file), ".traffic-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), t.file)
}

func (t *traffic) export(m *observe.Monitor, l *waitlist) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			if err := t.flush(m, l); err != nil {
				slog.Error("traffic snapshot failed", "error", err)
			}
			select {
			case <-tick.C:
			case <-stop:
				return
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		if t.flush(m, l) != nil {
			slog.Error("final traffic snapshot failed")
		}
	}
}
