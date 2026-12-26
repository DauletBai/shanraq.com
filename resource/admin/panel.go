package admin

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
	"shanraq.com/resource"
)

//go:embed panel.html
var panelHTML []byte

//go:embed panel.js
var panelJS []byte

var identifier = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

// Panel manages all rows in one generated collection, in a single workspace database.
type Panel struct {
	db        *sql.DB
	key       []byte
	name      string
	fields    []Field
	workspace string
	links     []Field
	actions   func(*sql.Tx, resource.Policy) shnrq.Resource
	load      func(context.Context, *sql.Tx, []int64) ([]byte, error)
}

func cloneFields(fields []Field) []Field {
	fields = slices.Clone(fields)
	for i := range fields {
		fields[i].Options = slices.Clone(fields[i].Options)
	}
	return fields
}

// NewPanel binds the generated service and batch reader to the same transactions.
// The metadata must be trusted. Read access covers every field and referenced ID.
func NewPanel[T any](db *sql.DB, key []byte, name string, fields []Field, actions func(*sql.Tx, resource.Policy) shnrq.Resource, load func(context.Context, *sql.Tx, []int64) ([]T, error)) (*Panel, error) {
	if db == nil || len(key) != 32 || !identifier.MatchString(name) || len(fields) == 0 || actions == nil || load == nil {
		return nil, errors.New("admin: invalid panel configuration")
	}
	seen := map[string]bool{"id": true}
	for _, f := range fields {
		if !identifier.MatchString(f.Name) || seen[f.Name] || (f.Target != "" && !identifier.MatchString(f.Target)) {
			return nil, errors.New("admin: invalid column or relation")
		}
		seen[f.Name] = true
	}
	p := &Panel{db: db, key: slices.Clone(key), name: name, fields: cloneFields(fields), actions: actions}
	p.load = func(ctx context.Context, tx *sql.Tx, ids []int64) ([]byte, error) {
		rows, err := load(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		return json.Marshal(rows)
	}
	if _, err := p.sessions(db, ""); err != nil {
		return nil, err
	}
	return p, nil
}

func policy(ctx context.Context, subject string, op resource.Operation, _ int64) bool {
	i, ok := auth.Current(ctx)
	if !ok || subject != i.Username {
		return false
	}
	switch op {
	case resource.List, resource.Get:
		return i.Can("read")
	case resource.Create, resource.Replace:
		return i.Can("write")
	case resource.Delete:
		return i.Can("delete")
	}
	return false
}

// Handler serves a dedicated HTTPS origin. Do not mount alongside public routes.
func (p *Panel) Handler() (web.Handler, error) {
	if p.workspace != "" {
		return nil, errors.New("use ServeWorkspace for a named workspace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return p.ServeWorkspace(ctx)
}
func (p *Panel) handler() (web.Handler, error) {
	s, err := p.sessions(p.db, "")
	if err != nil {
		return nil, err
	}
	logo, err := assets.Public.ReadFile("brand/shanraq.svg")
	if err != nil {
		return nil, err
	}
	var routes web.Routes
	routes.Handle("GET /", asset("text/html", panelHTML))
	routes.Handle("GET /admin.css", asset("text/css", styles))
	routes.Handle("GET /admin.js", asset("text/javascript", script))
	routes.Handle("GET /panel.js", asset("text/javascript", panelJS))
	routes.Handle("GET /mark.svg", asset("image/svg+xml", logo))
	s.Register(&routes)
	routes.Handle("GET /model", s.RequireMFA("read")(func(w *web.Response, r *web.Request) {
		i, _ := auth.Current(r.Context())
		if len(i.Roles) != 1 {
			web.Error(w, "Invalid role", 403)
			return
		}
		web.JSON(w, 200, map[string]any{
			"name": p.name, "fields": p.fields, "role": p.roleName(i.Roles[0], i.Permissions), "workspace": p.workspace, "links": p.links,
			"username": i.Username, "permissions": i.Permissions,
		})
	}))
	routes.Handle("GET /records", s.RequireMFA("read")(p.list))
	routes.Handle("GET /references/{id}", s.RequireMFA("read")(p.references))
	routes.Handle("POST /records", s.RequireMFA("write")(p.write))
	routes.Handle("PUT /records/{id}", s.RequireMFA("write")(p.write))
	routes.Handle("DELETE /records/{id}", s.RequireMFA("delete")(p.write))
	routes.Handle("GET /team", s.RequireMFA("team")(p.team))
	routes.Handle("POST /team", s.RequireMFA("team")(p.change))
	routes.Handle("PUT /team", s.RequireMFA("team")(p.change))
	routes.Handle("GET /audit", s.RequireMFA("audit")(p.audit))
	routes.Handle("GET /profiles", s.RequireMFA("team")(p.profiles))
	routes.Handle("POST /profiles", s.RequireMFA("team")(p.addProfile))
	routes.Handle("GET /stats", s.RequireMFA("audit")(p.stats))
	routes.Handle("GET /links/{id}", s.RequireMFA("read")(p.relations))
	routes.Handle("PUT /links/{id}", s.RequireMFA("write")(p.relations))
	routes.Handle("POST /import", s.RequireMFA("import", "write")(p.importRows))
	routes.Handle("GET /export", s.RequireMFA("export")(p.exportRows))
	h := routes.Compile()
	return func(w *web.Response, r *web.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'; form-action 'self'")
		if (r.Method == "POST" || r.Method == "PUT") && !strings.HasPrefix(r.URL.Path, "/auth/") && (len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/json") {
			web.Error(w, "Expected JSON", 415)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		h(w, r.WithContext(ctx))
	}, nil
}
func failure(w *web.Response) { web.Error(w, "Unable to complete request", 500) }

func (p *Panel) write(w *web.Response, r *web.Request) {
	ctx := r.Context()
	actor, _ := auth.Subject(ctx)
	var reply shnrq.Reply
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		input := shnrq.Input{Subject: actor, ID: r.ID, Method: r.Method, Body: r.Body, Param: []byte(r.Param), Path: []byte(r.URL.Path), Query: r.URL.Query()}
		if r.Method == "POST" {
			var err error
			reply, err = p.create(ctx, tx, actor, input)
			return err
		}
		if err := p.lock(tx, r); err != nil {
			return err
		}
		a := p.actions(tx, policy)
		action := a.Replace
		if r.Method == "DELETE" {
			action = a.Delete
		}
		reply = action(ctx, input)
		if reply.Status < 200 || reply.Status >= 300 {
			return errRejected
		}
		return p.log(ctx, tx, actor, r.Method, r.Param)
	})
	if err != nil && (!errors.Is(err, errRejected) || reply.Status == 0) {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(reply.Status)
	if len(reply.Body) > 0 {
		w.Write(reply.Body)
	}
}

var errRejected = errors.New("admin: rejected write")

// Values are bound separately. Only generated identifiers enter the SQL.
func (p *Panel) query(raw string) (string, []any, bool) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "", nil, false
	}
	for k, v := range q {
		if len(v) != 1 || len(v[0]) > 160 || !slices.Contains([]string{"q", "field", "value", "sort", "dir", "page"}, k) {
			return "", nil, false
		}
	}
	page := 0
	if q.Has("page") {
		page, err = strconv.Atoi(q.Get("page"))
		if err != nil || page < 0 || page > 100000 {
			return "", nil, false
		}
	}
	sort := q.Get("sort")
	if sort == "" {
		sort = "id"
	}
	field := q.Get("field")
	validSort := sort == "id"
	validFilter := field == "" || field == "id"
	cols := []string{"id::text"}
	for _, f := range p.fields {
		validSort = validSort || sort == f.Name
		validFilter = validFilter || field == f.Name
		cols = append(cols, `"`+f.Name+`"::text`)
	}
	if !validSort || !validFilter || field == "" && q.Get("value") != "" {
		return "", nil, false
	}
	dir := " ASC"
	switch q.Get("dir") {
	case "", "asc":
	case "desc":
		dir = " DESC"
	default:
		return "", nil, false
	}
	sqlText := `SELECT id,xmin::text FROM "` + p.name + `" WHERE true`
	args := []any{page * 10}
	if field != "" {
		sqlText += ` AND "` + field + `"::text=$2`
		args = append(args, q.Get("value"))
	}
	if q.Get("q") != "" {
		args = append(args, q.Get("q"))
		sqlText += ` AND strpos(lower(concat_ws(' ',` + strings.Join(cols, ",") + `)),lower($` + strconv.Itoa(len(args)) + `::text))>0`
	}
	sqlText += ` ORDER BY "` + sort + `"` + dir + " NULLS LAST,id ASC LIMIT 11 OFFSET $1"
	return sqlText, args, true
}

func (p *Panel) list(w *web.Response, r *web.Request) {
	p.readPage(w, r, false)
}
func (p *Panel) readPage(w *web.Response, r *web.Request, export bool) {
	q, args, ok := p.query(r.URL.RawQuery)
	if !ok {
		web.Error(w, "Check filters", 400)
		return
	}
	ctx := r.Context()
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		failure(w)
		return
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	var ids []int64
	var versions []string
	for rows.Next() {
		var id int64
		var version string
		if rows.Scan(&id, &version) != nil {
			failure(w)
			return
		}
		ids = append(ids, id)
		versions = append(versions, version)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	b, err := p.load(ctx, tx, ids)
	if err != nil || tx.Commit() != nil {
		failure(w)
		return
	}
	p.sendPage(w, b, versions, export)
}

func (p *Panel) references(w *web.Response, r *web.Request) {
	for _, f := range slices.Concat(p.fields, p.links) {
		if f.Name != r.Param || f.Target == "" {
			continue
		}
		prefix := r.URL.Query().Get("q")
		if prefix != "" {
			if n, err := strconv.ParseInt(prefix, 10, 64); err != nil || n < 1 {
				web.Error(w, "Invalid ID", 400)
				return
			}
		}
		rows, err := p.db.QueryContext(r.Context(), `SELECT id::text FROM "`+f.Target+`" WHERE starts_with(id::text,$1) ORDER BY id::bigint LIMIT 20`, prefix)
		if err != nil {
			failure(w)
			return
		}
		defer rows.Close()
		ids := []string{}
		for rows.Next() {
			var id string
			if rows.Scan(&id) != nil {
				failure(w)
				return
			}
			ids = append(ids, id)
		}
		if rows.Err() != nil {
			failure(w)
			return
		}
		web.JSON(w, 200, ids)
		return
	}
	web.Error(w, "Unknown reference", 404)
}
