package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"shanraq.com/resource"
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// Field links a public JSON name to a typed accessor and a PostgreSQL column.
type Field[T any] struct {
	name, kind  string
	value       func(T) any
	compareRows func(T, T) int
}

// Column describes one sortable, filterable and writable property.
func Column[T any, V string | int64 | bool](name string, get func(T) V) Field[T] {
	if !identifier.MatchString(name) || get == nil {
		panic("api: invalid column")
	}
	var zero V
	kind := "string"
	switch any(zero).(type) {
	case bool:
		kind = "boolean"
	case int64:
		kind = "integer"
	}
	return Field[T]{
		name: name, kind: kind,
		value: func(m T) any { return get(m) },
		// Keep both values inside the typed closure. Returning them through
		// value would allocate on each comparison of strings and large IDs.
		compareRows: func(a, b T) int { return compare(get(a), get(b)) },
	}
}

func (f Field[T]) parse(s string) (any, error) {
	switch f.kind {
	case "integer":
		return strconv.ParseInt(s, 10, 64)
	case "boolean":
		if s == "true" || s == "false" {
			return s == "true", nil
		}
	case "string":
		if utf8.ValidString(s) && !strings.ContainsRune(s, 0) {
			return s, nil
		}
	}
	return nil, problem(400, "invalid_filter")
}

func compare(a, b any) int {
	switch v := a.(type) {
	case int64:
		return cmp.Compare(v, b.(int64))
	case bool:
		if v == b {
			return 0
		}
		if v {
			return 1
		}
		return -1
	default:
		return strings.Compare(v.(string), b.(string))
	}
}

type filter[T any] struct {
	field Field[T]
	value any
}
type cursor struct {
	Scope string `json:"s"`
	ID    int64  `json:"i"`
	Key   string `json:"k"`
}

// Query is built only from registered fields. Cursor values are data, never SQL.
type Query[T any] struct {
	id       func(T) int64
	order    Field[T]
	desc     bool
	limit    int
	filters  []filter[T]
	position cursor
	key      any
}

// Build the unfiltered cursor scope once per route. A page size does not
// participate in that scope. Delegate all other syntax to the full parser.
func routeQuery[T any](path string, fields []Field[T], id func(T) int64) func(string) (Query[T], error) {
	defaults, err := parse("", path, fields, id)
	if err != nil {
		panic(err)
	}
	return func(raw string) (Query[T], error) {
		if raw == "" {
			return defaults, nil
		}
		if size, ok := strings.CutPrefix(raw, "limit="); ok && len(size) <= 3 {
			if n, err := strconv.ParseUint(size, 10, 8); err == nil && n >= 1 && n <= resource.MaxPageSize {
				q := defaults
				q.limit = int(n)
				return q, nil
			}
		}
		return parse(raw, path, fields, id)
	}
}

func parse[T any](raw, path string, fields []Field[T], id func(T) int64) (Query[T], error) {
	q := Query[T]{id: id, limit: 50}
	params, err := url.ParseQuery(raw)
	if err != nil {
		return q, problem(400, "invalid_query")
	}
	for _, v := range params {
		if len(v) != 1 {
			return q, problem(400, "duplicate_parameter")
		}
	}
	if params.Has("limit") {
		q.limit, err = strconv.Atoi(params.Get("limit"))
		if err != nil || q.limit < 1 || q.limit > resource.MaxPageSize {
			return q, problem(400, "invalid_limit")
		}
		params.Del("limit")
	}
	order := "id"
	if params.Has("sort") {
		order = params.Get("sort")
	}
	name, desc := strings.CutPrefix(order, "-")
	q.desc = desc
	token, has := params["cursor"]
	params.Del("cursor")
	scope := sha256.Sum256([]byte(path + "?" + params.Encode()))
	q.position.Scope = base64.RawURLEncoding.EncodeToString(scope[:12])
	params.Del("sort")
	for _, field := range fields {
		if name == field.name {
			q.order = field
		}
		key := "filter[" + field.name + "]"
		if params.Has(key) {
			v, err := field.parse(params.Get(key))
			if err != nil || field.name == "id" && v.(int64) < 1 {
				return q, problem(400, "invalid_filter")
			}
			q.filters = append(q.filters, filter[T]{field, v})
			params.Del(key)
		}
	}
	if q.order.name == "" {
		return q, problem(400, "invalid_sort")
	}
	if len(params) != 0 {
		return q, problem(400, "unknown_parameter")
	}
	if has {
		var c cursor
		b, err := base64.RawURLEncoding.Strict().DecodeString(token[0])
		if err != nil || json.Unmarshal(b, &c, json.RejectUnknownMembers(true)) != nil || c.ID <= 0 || c.Scope != q.position.Scope {
			return q, problem(400, "invalid_cursor")
		}
		q.key, err = q.order.parse(c.Key)
		if err != nil || name == "id" && q.key != c.ID {
			return q, problem(400, "invalid_cursor")
		}
		q.position = c
	}
	return q, nil
}

func (q Query[T]) next(row T) (string, error) {
	c := cursor{Scope: q.position.Scope, ID: q.id(row), Key: fmt.Sprint(q.order.value(row))}
	b, err := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b), err
}

// Memory adds versioned queries to the same store used by legacy routes.
type Memory[T, Input any] struct{ *resource.Memory[T, Input] }

func (m Memory[T, Input]) Search(ctx context.Context, q Query[T]) ([]T, error) {
	// Store.List already returns server-assigned IDs in ascending order.
	// Include one extra row for the continuation token.
	if q.order.name == "id" && !q.desc && len(q.filters) == 0 {
		return m.List(ctx, q.position.ID, q.limit+1)
	}
	rows, err := m.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	direction := 1
	if q.desc {
		direction = -1
	}
	rows = slices.DeleteFunc(rows, func(row T) bool {
		for _, f := range q.filters {
			if f.field.value(row) != f.value {
				return true
			}
		}
		if q.position.ID == 0 {
			return false
		}
		diff := compare(q.order.value(row), q.key)
		if diff == 0 {
			diff = cmp.Compare(q.id(row), q.position.ID)
		}
		return diff*direction <= 0
	})
	slices.SortFunc(rows, func(a, b T) int {
		diff := q.order.compareRows(a, b)
		if diff == 0 {
			diff = cmp.Compare(q.id(a), q.id(b))
		}
		return diff * direction
	})
	return rows[:min(q.limit+1, len(rows))], ctx.Err()
}

func (f Field[T]) sql() string {
	col := `"` + f.name + `"`
	if f.kind == "string" {
		col += ` COLLATE "C"`
	}
	return col
}

// Limit returns the requested page size, excluding the lookahead row.
func (q Query[T]) Limit() int { return q.limit }

// PostgreSQL returns a parameterized WHERE/ORDER BY/LIMIT suffix for a
// trusted SELECT. It fetches one extra row to detect another page.
func (q Query[T]) PostgreSQL() (string, []any) {
	if q.order.name == "" {
		panic("api: uninitialized query")
	}
	args := make([]any, 0, len(q.filters)+3)
	bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	var where []string
	for _, f := range q.filters {
		where = append(where, f.field.sql()+" = "+bind(f.value))
	}
	dir, op := " ASC", " > "
	if q.desc {
		dir, op = " DESC", " < "
	}
	col := q.order.sql()
	order := col + dir
	if q.order.name != "id" {
		order += `, "id"` + dir
	}
	if q.position.ID > 0 {
		if q.order.name == "id" {
			where = append(where, col+op+bind(q.position.ID))
		} else {
			where = append(where, "("+col+`, "id")`+op+"("+bind(q.key)+", "+bind(q.position.ID)+")")
		}
	}
	suffix := ""
	if len(where) > 0 {
		suffix = " WHERE " + strings.Join(where, " AND ")
	}
	return suffix + " ORDER BY " + order + " LIMIT " + bind(q.limit+1), args
}
