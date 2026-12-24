package main

import (
	"database/sql"
	"strings"
	"unicode"
	"unicode/utf8"

	"shanraq.com/jethttp/web"
)

const profileSQL = `SELECT jsonb_build_object(
 'addresses', coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'label',label,'address',address) ORDER BY id DESC) FROM shanraq.tea_addresses WHERE username=$1),'[]'),
 'favorites', coalesce((SELECT jsonb_agg(product ORDER BY product) FROM shanraq.tea_favorites WHERE username=$1),'[]'),
 'reviews', coalesce((SELECT jsonb_agg(jsonb_build_object('id',product,'stars',stars,'text',body) ORDER BY product) FROM shanraq.tea_reviews WHERE username=$1),'[]')
)`

func (s store) profile(r *web.Request, owner string) (any, error) {
	return queryJSON(r.Context(), s.db, profileSQL, owner)
}

type update struct {
	Action  string `json:"action"`
	ID      int64  `json:"id"`
	Label   string `json:"label"`
	Address string `json:"address"`
	Text    string `json:"text"`
	Stars   int    `json:"stars"`
}

func validText(v string, limit int) bool {
	return v != "" && utf8.RuneCountInString(v) <= limit && !strings.ContainsFunc(v, func(c rune) bool { return unicode.IsControl(c) && c != '\n' })
}

func (s store) change(r *web.Request, owner string) (any, error) {
	var u update
	if err := decode(r, &u); err != nil {
		return nil, err
	}
	ctx := r.Context()
	return s.write(ctx, owner, func(tx *sql.Tx) (any, error) {
		var err error
		switch u.Action {
		case "address", "delete-address":
			// Edits issue a new ID. A checkout with a stale selection must be reviewed.
			if u.ID != 0 || u.Action == "delete-address" {
				res, e := tx.ExecContext(ctx, "DELETE FROM shanraq.tea_addresses WHERE username=$1 AND id=$2", owner, u.ID)
				if e != nil {
					return nil, e
				}
				if n, _ := res.RowsAffected(); n != 1 {
					return nil, problem("address_changed")
				}
			}
			if u.Action == "address" {
				label, address := strings.TrimSpace(u.Label), strings.TrimSpace(u.Address)
				if !validText(label, 32) || !validText(address, 200) {
					return nil, problem("invalid_address")
				}
				var count int
				if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM shanraq.tea_addresses WHERE username=$1", owner).Scan(&count); err != nil {
					return nil, err
				}
				if count >= 10 {
					return nil, problem("address_limit")
				}
				_, err = tx.ExecContext(ctx, "INSERT INTO shanraq.tea_addresses(username,label,address) VALUES ($1,$2,$3)", owner, label, address)
			}
		case "favorite", "unfavorite", "review", "delete-review":
			var ok bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM shanraq.tea_products WHERE id=$1 AND parent_id IS NULL)", u.ID).Scan(&ok); err != nil {
				return nil, err
			}
			if !ok {
				return nil, problem("invalid_product")
			}
			switch u.Action {
			case "favorite":
				_, err = tx.ExecContext(ctx, "INSERT INTO shanraq.tea_favorites(username,product) VALUES ($1,$2) ON CONFLICT DO NOTHING", owner, u.ID)
			case "unfavorite":
				_, err = tx.ExecContext(ctx, "DELETE FROM shanraq.tea_favorites WHERE username=$1 AND product=$2", owner, u.ID)
			case "review":
				text := strings.TrimSpace(u.Text)
				if u.Stars < 1 || u.Stars > 5 || !validText(text, 500) {
					return nil, problem("invalid_review")
				}
				_, err = tx.ExecContext(ctx, `INSERT INTO shanraq.tea_reviews(username,product,stars,body) VALUES ($1,$2,$3,$4)
      ON CONFLICT (username,product) DO UPDATE SET stars=excluded.stars,body=excluded.body`, owner, u.ID, u.Stars, text)
			case "delete-review":
				_, err = tx.ExecContext(ctx, "DELETE FROM shanraq.tea_reviews WHERE username=$1 AND product=$2", owner, u.ID)
			}
		default:
			return nil, problem("invalid_request")
		}
		if err != nil {
			return nil, err
		}
		return queryJSON(ctx, tx, profileSQL, owner)
	})
}
