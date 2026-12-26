package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"

	shnrq "shanraq.com"
	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

var errStale = errors.New("admin: outdated version")

func matchesVersion(r *web.Request, version string) bool {
	vals := r.Header.Values("If-Match")
	return len(vals) == 1 && vals[0] == strconv.Quote(version)
}

// The list and row version are read in the same repeatable-read snapshot.
// Hold the row lock through the write and its audit entry.
func (p *Panel) lock(tx *sql.Tx, r *web.Request) error {
	var version string
	id, err := strconv.ParseInt(r.Param, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != r.Param {
		return errRejected
	}
	err = tx.QueryRowContext(r.Context(), `SELECT xmin::text FROM "`+p.name+`" WHERE id=$1 FOR UPDATE`, id).Scan(&version)
	if err != nil {
		return err
	}
	if !matchesVersion(r, version) {
		return errStale
	}
	return nil
}

func writeError(w *web.Response, err error) {
	switch {
	case errors.Is(err, errFlow):
		web.JSON(w, 409, map[string]string{"error": "workflow_conflict"})
	case errors.Is(err, errReviewer):
		web.JSON(w, 403, map[string]string{"error": "owner_required"})
	case errors.Is(err, errStale):
		web.Error(w, "Refresh before updating this record", 412)
	case errors.Is(err, sql.ErrNoRows):
		web.Error(w, "Record missing", 404)
	case errors.Is(err, errRejected):
		web.Error(w, "Invalid input", 400)
	default:
		failure(w)
	}
}

func (p *Panel) create(ctx context.Context, tx *sql.Tx, actor string, input shnrq.Input) (shnrq.Reply, error) {
	reply := p.actions(tx, policy).Create(ctx, input)
	if reply.Status < 200 || reply.Status >= 300 {
		return reply, errRejected
	}
	var row struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(reply.Body, &row) != nil || row.ID <= 0 {
		return reply, errors.New("missing ID")
	}
	if p.flow != nil {
		if err := p.checkInitial(ctx, tx, row.ID); err != nil {
			if errors.Is(err, errFlow) {
				return shnrq.Reply{}, errRejected
			}
			return shnrq.Reply{}, err
		}
	}
	return reply, p.log(ctx, tx, actor, "POST", strconv.FormatInt(row.ID, 10))
}

func (p *Panel) importRows(w *web.Response, r *web.Request) {
	var batch []json.RawMessage
	if len(r.Body) > 65536 || json.Unmarshal(r.Body, &batch) != nil || len(batch) == 0 || len(batch) > 100 {
		web.Error(w, "Expected an array of 1 to 100 records", 400)
		return
	}
	ctx := r.Context()
	actor, _ := auth.Subject(ctx)
	var failed int
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		for index, b := range batch {
			failed = index + 1
			if len(b) == 0 || b[0] != '{' {
				return errRejected
			}
			reply, err := p.create(ctx, tx, actor, shnrq.Input{Subject: actor, ID: r.ID, Method: "POST", Path: []byte("/records"), Body: b})
			if err != nil {
				if errors.Is(err, errRejected) && reply.Status >= 500 {
					return errors.New("import storage error")
				}
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errRejected) {
		web.JSON(w, 422, map[string]int{"row": failed})
		return
	}
	if err != nil {
		failure(w)
		return
	}
	web.JSON(w, 201, map[string]int{"created": len(batch)})
}

func (p *Panel) exportRows(w *web.Response, r *web.Request) {
	p.readPage(w, r, true)
}

// A page exports input values only. Preserve the original JSON number tokens.
func (p *Panel) sendPage(w *web.Response, b []byte, versions []string, export bool) {
	var rows []map[string]json.RawMessage
	if json.Unmarshal(b, &rows) != nil || len(rows) != len(versions) {
		failure(w)
		return
	}
	if p.grant != nil && export {
		web.Error(w, "Restricted access", 403)
		return
	}
	if export {
		rows = rows[:min(len(rows), 10)]
		for _, row := range rows {
			delete(row, "id")
		}
		data, err := json.Marshal(rows)
		if err != nil {
			failure(w)
			return
		}
		if len(data) > 65536 {
			web.Error(w, "Narrow the result set to 64 KiB", 413)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+p.name+`.json"`)
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
		return
	}
	out := make([]map[string]string, len(rows))
	for i, row := range rows {
		item := map[string]string{"_version": versions[i]}
		for k, v := range row {
			if p.grant == nil || p.hasColumn(k) {
				item[k] = string(v)
			}
		}
		out[i] = item
	}
	web.JSON(w, 200, out)
}

func validIDs(ids []string) bool {
	if ids == nil || len(ids) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// Link sets are independent of model inputs. Reject oversized sets rather than
// silently deleting links that could not be displayed in the editor.
func (p *Panel) relations(w *web.Response, r *web.Request) {
	field := r.URL.Query().Get("field")
	i := slices.IndexFunc(p.links, func(f Field) bool { return f.Name == field })
	if i < 0 {
		web.Error(w, "Unknown relation", 404)
		return
	}
	table := `"` + p.name + "_" + field + `"`
	id, err := strconv.ParseInt(r.Param, 10, 64)
	if err != nil || id < 1 {
		web.Error(w, "Invalid ID", 400)
		return
	}
	var in struct {
		Before []string `json:"before"`
		IDs    []string `json:"ids"`
	}
	update := r.Method == "PUT"
	if update && (jsonv2.Unmarshal(r.Body, &in, jsonv2.RejectUnknownMembers(true)) != nil || !validIDs(in.Before) || !validIDs(in.IDs)) {
		writeError(w, errRejected)
		return
	}
	ctx := r.Context()
	actor, _ := auth.Subject(ctx)
	current := []string{}
	err = postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		if update {
			if err := p.lock(tx, r); err != nil {
				return err
			}
		}
		query := "SELECT target_id FROM " + table + " WHERE owner_id=$1 ORDER BY target_id LIMIT 101"
		if update {
			query += " FOR UPDATE"
		}
		rows, err := tx.QueryContext(ctx, query, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var target string
			if err := rows.Scan(&target); err != nil {
				return err
			}
			current = append(current, target)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !update {
			return nil
		}
		if !slices.Equal(current, in.Before) {
			return errStale
		}
		for _, old := range current {
			if !slices.Contains(in.IDs, old) {
				n, _ := strconv.ParseInt(old, 10, 64)
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE owner_id=$1 AND target_id=$2", id, n); err != nil {
					return err
				}
			}
		}
		for _, target := range in.IDs {
			if !slices.Contains(current, target) {
				n, _ := strconv.ParseInt(target, 10, 64)
				if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (owner_id,target_id) VALUES ($1,$2)", id, n); err != nil {
					var state interface{ SQLState() string }
					if errors.As(err, &state) && state.SQLState() == "23503" {
						return errRejected
					}
					return err
				}
			}
		}
		return p.log(ctx, tx, actor, "links", fmt.Sprintf("%d · %s", id, field))
	})
	if err != nil {
		writeError(w, err)
		return
	}
	if len(current) > 100 {
		web.Error(w, "Too many links", 413)
		return
	}
	if update {
		w.WriteHeader(204)
		return
	}
	web.JSON(w, 200, current)
}
