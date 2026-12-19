package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	shnrq "shanraq.com"
)

func validLabel(s string, limit int) bool {
	return s != "" && utf8.RuneCountInString(s) <= limit && strings.IndexFunc(s, unicode.IsControl) < 0
}

type productEdit struct {
	product
	Photo       []byte `json:"photo"`
	RemovePhoto bool   `json:"remove_photo"`
}

// Never serve uploaded bytes verbatim. Check dimensions before allocating pixels.
func normalizePhoto(src []byte) ([]byte, error) {
	invalid := &shnrq.Problem{Status: 422, Code: "invalid_photo"}
	if len(src) > 1<<20 {
		return nil, invalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1600 || cfg.Height > 1600 {
		return nil, invalid
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, invalid
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}) != nil || out.Len() > 1<<20 {
		return nil, invalid
	}
	return out.Bytes(), nil
}

func productPhoto(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
		if err != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		var photo []byte
		err = db.QueryRowContext(ctx, "SELECT photo FROM products WHERE id=$1 AND photo IS NOT NULL AND NOT archived", id).Scan(&photo)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			shnrq.WriteError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=60")
		w.Write(photo)
	}
}

func saveProduct(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (product, error) {
		input, err := shnrq.Decode[productEdit](r, 1450000)
		p := input.product
		if err != nil {
			return p, err
		}
		p.Name = strings.TrimSpace(p.Name)
		p.Origin = strings.TrimSpace(p.Origin)
		p.Description = strings.TrimSpace(p.Description)
		p.Category = strings.TrimSpace(p.Category)
		p.Variant = strings.TrimSpace(p.Variant)
		if p.Category == "" {
			p.Category = "Other"
		}
		if p.Variant == "" && p.Parent == 0 {
			p.Variant = "Standard"
		}
		if !validLabel(p.Name, 60) || !validLabel(p.Origin, 100) || !validLabel(p.Category, 40) || !validLabel(p.Variant, 32) ||
			utf8.RuneCountInString(p.Description) > 1500 || strings.ContainsRune(p.Description, 0) ||
			p.Cents < 1 || p.Cents > 1000000 || p.Stock < 0 || p.Stock > 1000000 || p.Discount < 0 || p.Discount > 90 ||
			p.ID < 0 || p.ID > 2147483647 || p.Parent < 0 || p.Parent > 2147483647 || p.Version < 0 || (p.ID == 0) != (p.Version == 0) {
			return p, &shnrq.Problem{Status: 422, Code: "invalid_product"}
		}
		var photo []byte
		if input.Photo != nil {
			if input.RemovePhoto {
				return p, &shnrq.Problem{Status: 422, Code: "invalid_photo"}
			}
			photo, err = normalizePhoto(input.Photo)
			if err != nil {
				return p, err
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		args := []any{p.Name, p.Origin, p.Description, p.Cents, p.Stock, p.Archived, p.Category, p.Variant, p.Discount, photo, p.Parent}
		// A variant always references a root SKU. A SKU cannot change families.
		query := `INSERT INTO products(name,origin,description,cents,stock,archived,category,variant,discount,photo,parent_id)
            SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11::integer,0)
            WHERE $11=0 OR EXISTS(SELECT FROM products WHERE id=$11 AND parent_id IS NULL)`
		if p.ID != 0 {
			query = `UPDATE products SET name=$1,origin=$2,description=$3,cents=$4,stock=$5,archived=$6,
                category=$7,variant=$8,discount=$9,photo=CASE WHEN $12 THEN NULL ELSE coalesce($10,photo) END,version=version+1
                WHERE coalesce(parent_id,0)=$11 AND id=$13 AND version=$14`
			args = append(args, input.RemovePhoto, p.ID, p.Version)
		}
		err = db.QueryRowContext(ctx, query+" RETURNING id,version,sale_cents,photo IS NOT NULL", args...).Scan(&p.ID, &p.Version, &p.Sale, &p.HasPhoto)
		if errors.Is(err, sql.ErrNoRows) {
			return p, &shnrq.Problem{Status: 409, Code: "product_changed"}
		}
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.ConstraintName == "product_options" {
			return p, &shnrq.Problem{Status: 409, Code: "duplicate_variant"}
		}
		return p, err
	})
}

type storefront struct {
	Name     string `json:"name"`
	Headline string `json:"headline"`
	Intro    string `json:"intro"`
	Accent   string `json:"accent"`
	Currency string `json:"currency"`
	Version  int64  `json:"version"`
}

func storefrontSettings(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (storefront, error) {
		var s storefront
		var err error
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if r.Method != http.MethodPost {
			err = db.QueryRowContext(ctx, "SELECT name,headline,intro,accent,currency,version FROM storefront").Scan(&s.Name, &s.Headline, &s.Intro, &s.Accent, &s.Currency, &s.Version)
			return s, err
		}
		s, err = shnrq.Decode[storefront](r, 4096)
		if err != nil {
			return s, err
		}
		s.Name = strings.TrimSpace(s.Name)
		s.Headline = strings.TrimSpace(s.Headline)
		s.Intro = strings.TrimSpace(s.Intro)
		if !validLabel(s.Name, 32) || !validLabel(s.Headline, 60) || !validLabel(s.Intro, 160) ||
			(s.Accent != "red" && s.Accent != "green" && s.Accent != "blue" && s.Accent != "plum") ||
			(s.Currency != "USD" && s.Currency != "EUR" && s.Currency != "GBP" && s.Currency != "KZT") {
			return s, &shnrq.Problem{Status: 422, Code: "invalid_settings"}
		}
		err = db.QueryRowContext(ctx, `UPDATE storefront SET name=$1,headline=$2,intro=$3,accent=$4,currency=$5,version=version+1
            WHERE version=$6 RETURNING version`, s.Name, s.Headline, s.Intro, s.Accent, s.Currency, s.Version).Scan(&s.Version)
		if errors.Is(err, sql.ErrNoRows) {
			return s, &shnrq.Problem{Status: 409, Code: "settings_changed"}
		}
		return s, err
	})
}
