package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"shanraq.com/jethttp/web"
)

type branding struct {
	Version  int64  `json:"version"`
	Name     string `json:"name"`
	Headline string `json:"headline"`
	Intro    string `json:"intro"`
	Accent   string `json:"accent"`
	Currency string `json:"currency"`
	Logo     []byte `json:"logo,omitempty"`
	Icon     []byte `json:"icon,omitempty"`
}

// Decode bounded raster images and discard file metadata before serving them.
func raster(data []byte, side int, mark bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > side || cfg.Height > side || len(data) > 1<<20 ||
		(kind != "png" && (mark || kind != "jpeg")) {
		return nil, problem("invalid_photo")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, problem("invalid_photo")
	}
	var out bytes.Buffer
	if kind == "png" {
		err = png.Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 90})
	}
	if err != nil || out.Len() > 2<<20 {
		return nil, problem("invalid_photo")
	}
	return out.Bytes(), nil
}

const storeJSON = `settings || jsonb_build_object('version',version)`

func (s store) storefront(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, "SELECT "+storeJSON+` || jsonb_build_object('policies',(SELECT jsonb_object_agg(kind,published) FROM shanraq.tea_documents WHERE published<>'')) FROM shanraq.tea_store`)
}
func (s store) saveStore(r *web.Request, _ string) (any, error) {
	var in branding
	if decodeLimit(r, &in, 512<<10) != nil {
		return nil, problem("invalid_settings")
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Headline = strings.TrimSpace(in.Headline)
	in.Intro = strings.TrimSpace(in.Intro)
	if !validText(in.Name, 32) || !validText(in.Headline, 60) || !validText(in.Intro, 160) || strings.Contains(in.Name+in.Headline, "\n") ||
		!slices.Contains([]string{"red", "green", "blue", "plum"}, in.Accent) || !slices.Contains([]string{"USD", "KZT", "GBP", "EUR"}, in.Currency) {
		return nil, problem("invalid_settings")
	}
	var err error
	if in.Logo, err = raster(in.Logo, 192, true); err != nil {
		return nil, problem("invalid_brand")
	}
	if in.Icon, err = raster(in.Icon, 64, true); err != nil {
		return nil, problem("invalid_brand")
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	result, err := queryJSON(r.Context(), s.db, `UPDATE shanraq.tea_store SET settings=$1::jsonb-'version',version=version+1
 WHERE version=$2 RETURNING `+storeJSON, string(raw), in.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("settings_changed")
	}
	return result, err
}

const visible = `NOT p.archived AND NOT EXISTS (SELECT FROM shanraq.tea_products parent WHERE parent.id=p.parent_id AND parent.archived)`
const productColumns = `id,name,parent_id,variant,cents,discount,stock,category,origin,description,photo,
 listing,jsonb_build_array(gallery1 IS NOT NULL,gallery2 IS NOT NULL,gallery3 IS NOT NULL) AS gallery,
 archived,version,picture IS NOT NULL AS has_photo,greatest(1,(cents*(100-discount)+50)/100) AS sale_cents`
const productsSQL = `SELECT coalesce(jsonb_agg(t ORDER BY id),'[]') FROM
 (SELECT ` + productColumns + ` FROM shanraq.tea_products p WHERE $1 OR (` + visible + `)) t`

func (s store) catalog(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, productsSQL, false)
}
func (s store) products(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, productsSQL, true)
}
func (s store) photo(w *web.Response, r *web.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 32)
	if err != nil || id <= 0 {
		w.WriteHeader(404)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var data []byte
	column := map[string]string{"": "picture", "1": "gallery1", "2": "gallery2", "3": "gallery3"}[r.URL.Query().Get("slot")]
	if column == "" {
		w.WriteHeader(404)
		return
	}
	err = s.db.QueryRowContext(ctx, "SELECT "+column+" FROM shanraq.tea_products p WHERE id=$1 AND "+column+" IS NOT NULL AND "+visible, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(500)
		return
	}
	kind := "image/jpeg"
	if bytes.HasPrefix(data, []byte("\x89PNG")) {
		kind = "image/png"
	}
	w.Header().Set("Content-Type", kind)
	w.Write(data)
}

type product struct {
	ID          int64  `json:"id"`
	Parent      int64  `json:"parent_id"`
	Version     int64  `json:"version"`
	Name        string `json:"name"`
	Origin      string `json:"origin"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Variant     string `json:"variant"`
	Cents       int    `json:"cents"`
	Stock       *int   `json:"stock"`
	Discount    int    `json:"discount"`
	Archived    bool   `json:"archived"`
	Photo       []byte `json:"photo"`
	Remove      bool   `json:"remove_photo"`
}

func (s store) saveProduct(r *web.Request, _ string) (any, error) {
	var p product
	if decodeLimit(r, &p, 2<<20) != nil {
		return nil, problem("invalid_product")
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Origin = strings.TrimSpace(p.Origin)
	p.Variant = strings.TrimSpace(p.Variant)
	p.Category = strings.TrimSpace(p.Category)
	if p.Category == "" {
		p.Category = "Other"
	}
	if p.Variant == "" && p.Parent == 0 {
		p.Variant = "Standard"
	}
	if p.ID < 0 || p.Parent < 0 || p.Parent > 2147483647 || p.ID > 2147483647 || (p.ID == 0) != (p.Version == 0) ||
		!validText(p.Name, 60) || !validText(p.Origin, 100) || !validText(p.Category, 40) || !validText(p.Variant, 32) ||
		(p.Description != "" && !validText(p.Description, 1500)) || p.Cents < 1 || p.Cents > 1000000 || p.Stock == nil || *p.Stock < 0 || *p.Stock > 1000000 ||
		p.Discount < 0 || p.Discount > 90 || p.Remove && len(p.Photo) > 0 {
		return nil, problem("invalid_product")
	}
	picture, err := raster(p.Photo, 1600, false)
	if err != nil {
		return nil, err
	}
	args := []any{p.Name, p.Origin, p.Category, p.Description, p.Variant, p.Cents, *p.Stock, p.Discount, p.Archived, picture, p.Parent}
	stmt := `INSERT INTO shanraq.tea_products(name,origin,category,description,variant,cents,stock,discount,archived,picture,parent_id,photo)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11::int,0),''
 WHERE $11=0 OR EXISTS(SELECT FROM shanraq.tea_products WHERE id=$11 AND parent_id IS NULL AND NOT archived)
 RETURNING id`
	if p.ID != 0 {
		stmt = `UPDATE shanraq.tea_products SET name=$1,origin=$2,category=$3,description=$4,variant=$5,cents=$6,stock=$7,discount=$8,
 archived=$9,picture=CASE WHEN $14 THEN NULL ELSE coalesce($10,picture) END
 WHERE coalesce(parent_id,0)=$11 AND id=$12 AND version=$13 RETURNING id`
		args = append(args, p.ID, p.Version, p.Remove)
	}
	var id int64
	err = s.db.QueryRowContext(r.Context(), stmt, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("product_changed")
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "tea_variant" {
		return nil, problem("duplicate_variant")
	}
	return id, err
}
