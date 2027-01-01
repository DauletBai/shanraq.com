package main

import (
	"crypto/rand"
	"encoding/binary"
	"math"
	"math/bits"
	template "shanraq.com/jettmpl/layout"
	"strconv"
	"strings"
	"time"

	"shanraq.com/jethttp/web"
)

const (
	excludeCookie = "__Host-shanraq_exclude"
	bucketCookie  = "__Host-shanraq_sample"
	bitmapSize    = 4096
)

func eligible(r *web.Request) bool {
	if _, err := getCookie(r, excludeCookie); err == nil || r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1" {
		return false
	}
	agent := strings.ToLower(r.Header.Get("User-Agent"))
	if !strings.Contains(agent, "mozilla/") {
		return false
	}
	for _, marker := range []string{"bot", "spider", "crawler", "headless", "preview", "lighthouse", "slurp", "monitor", "facebookexternalhit"} {
		if strings.Contains(agent, marker) {
			return false
		}
	}
	return !strings.Contains(r.Header.Get("Sec-Purpose"), "prefetch") && r.Header.Get("Purpose") != "prefetch"
}

func preference(w *web.Response, name, value string, seconds int) {
	setCookie(w, &cookie{Name: name, Value: value, Path: "/", MaxAge: seconds, HttpOnly: true, Secure: true, SameSite: "Lax"})
}

func sameSite(r *web.Request) bool {
	return r.Method == "POST" && r.Header.Get("Origin") == "https://shanraq.com" && len(r.Header.Values("Origin")) == 1
}

func publicPage(path string) bool {
	switch path {
	case "/", "/blood", "/blood/docs", "/examples/loom", "/blood/cli", "/blood/benchmarks", "/blood/studio", "/blood/store", "/go", "/rust", "/rust/docs", "/rust/benchmarks", "/rust/studio", "/rust/store", "/rust/cli", "/examples/settlement", "/docs", "/jethttp", "/examples", "/cli", "/benchmarks", "/store", "/studio", "/studio/desktop", "/studio/admin", waitPath, "/examples/catalog":
		return true
	}
	return false
}

// A browser shares a random bit with other browsers. The server keeps
// only hourly unions, never a list of visitors or their navigation paths.
func (t *traffic) view(w *web.Response, r *web.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path := r.Header.Get("X-Shanraq-Page")
	if !sameSite(r) || !publicPage(path) {
		web.Error(w, "Invalid view", 400)
		return
	}
	if eligible(r) {
		const size = 8 * bitmapSize
		slot := -1
		if c, err := getCookie(r, bucketCookie); err == nil {
			if v, err := strconv.ParseUint(c.Value, 10, 15); err == nil {
				slot = int(v)
			}
		}
		if slot < 0 {
			var b [2]byte
			rand.Read(b[:])
			slot = int(binary.BigEndian.Uint16(b[:])) % size
			preference(w, bucketCookie, strconv.Itoa(slot), 7*86400)
		}
		groups := t.dimensions(r)
		t.mu.Lock()
		h := t.current()
		if h.Dimensions == nil {
			h.Dimensions = make(map[string]int)
		}
		for _, key := range groups {
			h.Dimensions[key]++
		}
		h.Pages[path]++
		if len(h.Browsers) == 0 {
			h.Browsers = make([]byte, bitmapSize)
		}
		h.Browsers[slot/8] |= 1 << (slot % 8)
		t.mu.Unlock()
	}
	w.WriteHeader(204)
}

// Linear counting over the union avoids counting a returning browser
// once per hour. A saturated bitmap cannot provide a useful estimate.
func audience(hours []hour, last, window int64) int {
	var union [bitmapSize]byte
	for _, h := range hours {
		if age := last - h.Start; age >= 0 && age < window {
			for i, b := range h.Browsers {
				union[i] |= b
			}
		}
	}
	used := 0
	for _, b := range union {
		used += bits.OnesCount8(b)
	}
	const size = 8 * bitmapSize
	if used == size {
		return -1
	}
	return int(math.Round(-size * math.Log1p(-float64(used)/size)))
}

func (t *traffic) current() *hour {
	n := time.Now().Unix() / 3600
	h := &t.hours[n%168]
	if h.Start != n {
		*h = hour{Start: n, Pages: map[string]int{}, Demos: map[string]int{}}
	}
	return h
}

func privacy(pages *template.Template) web.Handler {
	return func(w *web.Response, r *web.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Robots-Tag", "noindex")
		if r.Method == "POST" {
			if !sameSite(r) {
				web.Error(w, "Invalid origin", 403)
				return
			}
			switch r.URL.RawQuery {
			case "exclude":
				preference(w, excludeCookie, "1", 365*86400)
				preference(w, bucketCookie, "", -1)
			case "include":
				preference(w, excludeCookie, "", -1)
			default:
				web.Error(w, "Invalid setting", 400)
				return
			}
			web.Redirect(w, "/privacy", 303)
			return
		}
		_, err := getCookie(r, excludeCookie)
		web.Render(w, 200, pages, "layout", struct {
			Section, Title string
			Excluded       bool
		}{"privacy", "Traffic preferences · Shan'raq", err == nil})
	}
}
