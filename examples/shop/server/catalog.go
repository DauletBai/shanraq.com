package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"shanraq.com/examples/shop"
	"shanraq.com/jethttp/web"
)

type property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type listing struct {
	Subcategory string     `json:"subcategory"`
	Attributes  []property `json:"attributes"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
}

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var separator = regexp.MustCompile(`[^a-z0-9]+`)

func listingLine(v string, n int) bool {
	return v == strings.TrimSpace(v) && !strings.Contains(v, "\n") && validText(v, n)
}

func (l listing) valid() bool {
	if l.Subcategory != "" && !listingLine(l.Subcategory, 40) || l.Title != "" && !listingLine(l.Title, 70) ||
		l.Description != "" && !listingLine(l.Description, 160) || l.Slug != "" && (len(l.Slug) > 64 || !slugPattern.MatchString(l.Slug)) || len(l.Attributes) > 8 {
		return false
	}
	seen := map[string]bool{}
	for _, a := range l.Attributes {
		key := strings.ToLower(a.Name)
		if seen[key] || !listingLine(a.Name, 40) || strings.Contains(a.Name, ":") || !listingLine(a.Value, 100) {
			return false
		}
		seen[key] = true
	}
	return true
}

func (s store) saveListing(r *web.Request, _ string) (any, error) {
	var in struct {
		ID       int       `json:"id"`
		Version  int64     `json:"version"`
		Category string    `json:"category"`
		Listing  listing   `json:"listing"`
		Photos   [3][]byte `json:"photos"`
		Remove   [3]bool   `json:"remove"`
	}
	if decodeLimit(r, &in, 2<<20) != nil || in.ID < 1 || in.ID > 2147483647 || in.Version < 1 || !listingLine(in.Category, 40) || !in.Listing.valid() {
		return nil, problem("invalid_listing")
	}
	for i, data := range in.Photos {
		if len(data) > 384<<10 || (len(data) > 0 && in.Remove[i]) {
			return nil, problem("invalid_photo")
		}
		image, err := raster(data, 1600, false)
		if err != nil {
			return nil, err
		}
		in.Photos[i] = image
	}
	var id int
	err := s.db.QueryRowContext(r.Context(), `UPDATE shanraq.tea_products SET category=$1,listing=$2,
 gallery1=CASE WHEN $3 THEN NULL ELSE coalesce($4,gallery1) END,
 gallery2=CASE WHEN $5 THEN NULL ELSE coalesce($6,gallery2) END,
 gallery3=CASE WHEN $7 THEN NULL ELSE coalesce($8,gallery3) END
 WHERE id=$9 AND version=$10 RETURNING id`, in.Category, in.Listing, in.Remove[0], in.Photos[0], in.Remove[1], in.Photos[1], in.Remove[2], in.Photos[2], in.ID, in.Version).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("product_changed")
	}
	return id, err
}

// The ID survives renames. Keep the automatic slug in sync with productURL.
func productPath(id int, name, variant, slug string) string {
	if slug == "" {
		slug = strings.Trim(separator.ReplaceAllString(strings.ToLower(name+" "+variant), "-"), "-")
		slug = strings.TrimRight(slug[:min(len(slug), 64)], "-")
		if slug == "" {
			slug = "product"
		}
	}
	return fmt.Sprintf("/products/%d-%s", id, slug)
}

func (s store) productPage(page string) web.Handler {
	return func(w *web.Response, r *web.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := shop.ProductID(strings.TrimPrefix(r.URL.Path, "/products/"))
		if id == 0 {
			w.WriteHeader(404)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		var raw []byte
		var brand string
		err := s.db.QueryRowContext(ctx, `SELECT to_jsonb(t),settings->>'name' FROM (SELECT `+productColumns+`
 FROM shanraq.tea_products p WHERE id=$1 AND `+visible+`) t CROSS JOIN shanraq.tea_store`, id).Scan(&raw, &brand)
		if errors.Is(err, sql.ErrNoRows) {
			w.WriteHeader(404)
			return
		}
		var sku struct {
			Name, Variant, Category, Description, Photo string
			Stock                                       int
			Price                                       int  `json:"sale_cents"`
			HasPhoto                                    bool `json:"has_photo"`
			Gallery                                     [3]bool
			Listing                                     listing
		}
		if err != nil || json.Unmarshal(raw, &sku) != nil {
			w.WriteHeader(500)
			return
		}
		l := sku.Listing
		path := productPath(id, sku.Name, sku.Variant, l.Slug)
		if r.URL.Path != path {
			web.Redirect(w, path, 301)
			return
		}

		// Only the two HTTPS hosts accepted by the standalone listener.
		origin := "https://127.0.0.1:18443"
		if r.Host == "localhost:18443" {
			origin = "https://localhost:18443"
		}
		url := origin + path
		title := l.Title
		if title == "" {
			title = sku.Name + " · " + sku.Variant + " · " + brand
		}
		description := l.Description
		if description == "" {
			description = sku.Description
		}
		price := fmt.Sprintf("%d.%02d", sku.Price/100, sku.Price%100)
		availability := "InStock"
		if sku.Stock == 0 {
			availability = "OutOfStock"
		}
		category := sku.Category
		if l.Subcategory != "" {
			category += " / " + l.Subcategory
		}
		data := map[string]any{
			"@context": "https://schema.org", "@type": "Product", "name": sku.Name + " · " + sku.Variant,
			"sku": strconv.Itoa(id), "category": category, "description": description, "url": url,
			"offers": map[string]string{"@type": "Offer", "priceCurrency": "USD", "price": price, "availability": "https://schema.org/" + availability, "url": url},
		}
		var images []string
		if sku.HasPhoto {
			images = append(images, fmt.Sprintf("%s/api/photo?id=%d", origin, id))
		} else if sku.Photo != "" {
			images = append(images, origin+sku.Photo)
		}
		for i, present := range sku.Gallery {
			if present {
				images = append(images, fmt.Sprintf("%s/api/photo?id=%d&slot=%d", origin, id, i+1))
			}
		}
		if len(images) > 0 {
			data["image"] = images
		}
		var attributes []map[string]string
		for _, a := range l.Attributes {
			attributes = append(attributes, map[string]string{"@type": "PropertyValue", "name": a.Name, "value": a.Value})
		}
		if len(attributes) > 0 {
			data["additionalProperty"] = attributes
		}
		// Marshal escapes HTML delimiters even in merchant-supplied text.
		ld, err := json.Marshal(data)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		esc := html.EscapeString
		head := `<title>` + esc(title) + `</title>
  <link rel="canonical" href="` + esc(url) + `">
  <meta name="description" content="` + esc(description) + `">
  <script type="application/ld+json">` + string(ld) + `</script>`
		markup := strings.NewReplacer(
			`<title>Tea House · Shanraq</title>`, head,
			`<h1>Loose leaf tea<span>.</span></h1>`, "<h1>"+esc(sku.Name)+"</h1>",
			`<div id="shelf"></div>`, `<div id="shelf"><p>`+esc(sku.Description)+" · "+esc(sku.Variant)+" · $"+price+"</p></div>",
		).Replace(page)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(markup))
	}
}
