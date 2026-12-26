package admin

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

type customer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Records int64  `json:"records"`
}

func validName(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 100 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Only expose names, never other columns that an application may store.
func (p *Panel) customers(w *web.Response, r *web.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	after := r.URL.Query().Get("after")
	var cursor int64
	if after != "" {
		var ok bool
		if cursor, ok = positiveID(after); !ok {
			writeError(w, errRejected)
			return
		}
	}
	if q != "" && !validName(q) {
		writeError(w, errRejected)
		return
	}
	rows, err := p.db.QueryContext(r.Context(), `SELECT c.id::text,c.name,c.xmin::text,
 (SELECT count(*) FROM "`+p.name+`" o WHERE o."`+p.flow.CustomerField+`"=c.id)
 FROM customers c WHERE c.id>$1 AND (strpos(lower(c.name),lower($2))>0 OR starts_with(c.id::text,$2))
 ORDER BY c.id LIMIT 21`, cursor, q)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	out := []customer{}
	for rows.Next() {
		var c customer
		if err = rows.Scan(&c.ID, &c.Name, &c.Version, &c.Records); err != nil {
			failure(w)
			return
		}
		out = append(out, c)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, out)
}

func (p *Panel) saveCustomer(w *web.Response, r *web.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if len(r.Body) > 2048 || json.Unmarshal(r.Body, &input, json.RejectUnknownMembers(true)) != nil {
		writeError(w, errRejected)
		return
	}
	name := strings.TrimSpace(input.Name)
	if !validName(name) {
		writeError(w, errRejected)
		return
	}
	ctx := r.Context()
	actor, _ := auth.Subject(ctx)
	id, ok := positiveID(r.Param)
	if r.Method == "PUT" && !ok {
		writeError(w, errRejected)
		return
	}
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		action := "customer_create"
		if r.Method == "PUT" {
			action = "customer_rename"
			var revision string
			if err := tx.QueryRowContext(ctx, "SELECT xmin::text FROM customers WHERE id=$1 FOR UPDATE", id).Scan(&revision); err != nil {
				return err
			}
			if !matchesVersion(r, revision) {
				return errStale
			}
			if _, err := tx.ExecContext(ctx, "UPDATE customers SET name=$1 WHERE id=$2", name, id); err != nil {
				return err
			}
		} else if err := tx.QueryRowContext(ctx, "INSERT INTO customers(name) VALUES($1) RETURNING id", name).Scan(&id); err != nil {
			return err
		}
		return p.log(ctx, tx, actor, action, strconv.FormatInt(id, 10))
	})
	var state interface{ SQLState() string }
	if errors.As(err, &state) && state.SQLState() == "23505" {
		web.JSON(w, 409, map[string]string{"error": "duplicate_customer"})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if r.Method == "PUT" {
		w.WriteHeader(204)
		return
	}
	web.JSON(w, 201, map[string]string{"id": strconv.FormatInt(id, 10)})
}
