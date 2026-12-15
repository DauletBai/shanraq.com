package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"shanraq.com/ratelimit"
)

//go:embed catalog.json
var defaultCatalog []byte

type listing struct {
	SKU, Kind, Title, Description, State, Link, Through, Offer string
	KZT, USD                                                   int64
}
type storeRequest struct {
	ID, Offer, Currency, Email string
	Minor                      int64
	Created                    time.Time
}
type storefront struct {
	checkout   checkoutConfig
	dir        string
	production bool
	limiter    *ratelimit.Limiter
	mu         sync.Mutex
}
type storePage struct {
	Section, Title, Message string
	Checkout                *checkout
	Software, Books         []listing
}

var storeID = regexp.MustCompile("^[A-Z2-7]{26,64}$")
var storeSKU = regexp.MustCompile("^[a-z0-9][a-z0-9-]{1,47}$")

func (p listing) valid() bool {
	if !storeSKU.MatchString(p.SKU) || strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Description) == "" {
		return false
	}
	if (p.Kind != "book" && p.Kind != "software") ||
		(p.SKU == "studio-developer" && p.Kind != "software") ||
		(p.SKU == "go-dmk" && p.Kind != "book") {
		return false
	}
	switch p.State {
	case "soon":
		return true
	case "waitlist":
		return p.SKU == "studio-developer"
	case "external":
		u, err := url.Parse(p.Link)
		return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
	case "available":
		if p.SKU == "studio-developer" {
			if _, err := time.Parse(time.DateOnly, p.Through); err != nil || p.Through < "2026-12-14" {
				return false
			}
		} else if p.Through != "" {
			return false
		}
		return p.SKU != "go-dmk" && storeID.MatchString(p.Offer) && p.KZT >= 0 && p.USD >= 0 && p.KZT < 100000000000 && p.USD < 100000000000 && (p.USD > 0 || p.KZT > 0)
	}
	return false
}
func (p listing) Token() string { return rand.Text() }

type quote struct{ Currency, Label string }

func (p listing) Prices() []quote {
	var prices []quote
	for _, v := range []struct {
		c string
		n int64
	}{{"KZT", p.KZT}, {"USD", p.USD}} {
		if v.n > 0 {
			prices = append(prices, quote{v.c, fmt.Sprintf("%s %d.%02d", v.c, v.n/100, v.n%100)})
		}
	}
	return prices
}

var invalidStore = errors.New("invalid store snapshot or private directory")

func (s *storefront) catalog() ([]listing, error) {
	data := defaultCatalog
	if s.dir != "" {
		st, err := os.Lstat(s.dir)
		if err != nil || !filepath.IsAbs(s.dir) || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return nil, invalidStore
		}
		path := filepath.Join(s.dir, "catalog.json")
		st, err = os.Lstat(path)
		if err == nil {
			if !st.Mode().IsRegular() || st.Size() > 1<<20 {
				return nil, invalidStore
			}
			data, err = os.ReadFile(path)
			if err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	var c struct {
		Version  int
		Products []listing
	}
	if json.Unmarshal(data, &c) != nil || c.Version != 1 || c.Products == nil || len(c.Products) > 200 {
		return nil, invalidStore
	}
	seen := map[string]bool{}
	for _, p := range c.Products {
		if !p.valid() || seen[p.SKU] || p.Offer != "" && seen[p.Offer] {
			return nil, invalidStore
		}
		seen[p.SKU] = true
		if p.Offer != "" {
			seen[p.Offer] = true
		}
	}
	return c.Products, nil
}

// Only this site process writes the queue. The operator imports a read-only
// snapshot. A repeated submission of the same form cannot add a second row.
func (s *storefront) enqueue(in storeRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, "inbox.json")
	var rows []storeRequest
	st, err := os.Lstat(path)
	if err == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 8<<20 {
			return invalidStore
		}
		b, e := os.ReadFile(path)
		if e != nil || json.Unmarshal(b, &rows) != nil || rows == nil {
			return invalidStore
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	next := rows[:0]
	for _, r := range rows {
		if r.ID == in.ID {
			if r.Email == in.Email && r.Offer == in.Offer && r.Currency == in.Currency {
				return nil
			}
			return invalidStore
		}
		if strings.HasPrefix(r.ID, in.ID[:16]) {
			return invalidStore
		}
		if r.Created.After(in.Created.Add(-30 * 24 * time.Hour)) {
			next = append(next, r)
		}
	}
	if len(next) >= 5000 {
		return invalidStore
	}
	f, err := os.CreateTemp(s.dir, ".inbox-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(append(next, in))
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
