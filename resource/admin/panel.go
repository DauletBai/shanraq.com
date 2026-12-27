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
	suite     *Suite
	grant     *sectionGrant
	db        *sql.DB
	key       []byte
	name      string
	fields    []Field
	workspace string
	flow      *Workflow
	tasks     []Task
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
// The metadata must be trusted. Standalone panels use whole-model grants.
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
	require := func(kind routeAccess, permissions ...string) func(web.Handler) web.Handler {
		return func(h web.Handler) web.Handler { return s.RequireMFA(permissions...)(p.enforce(kind, h)) }
	}
	routes.Handle("GET /model", require(describe, "read")(func(w *web.Response, r *web.Request) {
		i, _ := auth.Current(r.Context())
		if len(i.Roles) != 1 {
			web.Error(w, "Invalid role", 403)
			return
		}
		web.JSON(w, 200, map[string]any{
			"suite": p.metadata(), "name": p.name, "fields": p.fields, "role": p.roleName(i.Roles[0], i.Permissions), "workspace": p.workspace, "links": p.links,
			"jobs": len(p.tasks) > 0 && i.Can("team"), "workflow": p.visibleFlow(i.Can("team")), "username": i.Username, "permissions": i.Permissions,
		})
	}))
	routes.Handle("GET /records", require(browse, "read")(p.list))
	if len(p.tasks) > 0 {
		routes.Handle("GET /jobs", require(roleOnly, "team")(p.jobs))
		routes.Handle("POST /jobs", require(roleOnly, "team", "write")(p.manageJob))
	}
	if p.flow != nil {
		if p.flow.CustomerField != "" {
			routes.Handle("GET /customers", require(roleOnly, "read")(p.customers))
			routes.Handle("POST /customers", require(roleOnly, "team", "write")(p.saveCustomer))
			routes.Handle("PUT /customers/{id}", require(roleOnly, "team", "write")(p.saveCustomer))
		}
		if p.flow.Notify {
			routes.Handle("GET /notices", require(roleOnly, "write")(p.inbox))
			routes.Handle("POST /notices/{id}", require(roleOnly, "write")(p.acknowledge))
		}
		routes.Handle("GET /workflow", require(roleOnly, "write")(p.inbox))
		routes.Handle("GET /workflow/{id}", require(roleOnly, "write")(p.inbox))
		routes.Handle("GET /snapshot/{id}", require(roleOnly, "team", "write")(p.previewEvent))
		routes.Handle("POST /workflow/{id}", require(roleOnly, "write")(p.advance))
	}
	routes.Handle("GET /report", require(roleOnly, "read")(p.report))
	routes.Handle("GET /references/{id}", require(roleOnly, "read")(p.references))
	routes.Handle("POST /records", require(modify, "write")(p.write))
	routes.Handle("PUT /records/{id}", require(modify, "write")(p.write))
	routes.Handle("DELETE /records/{id}", require(roleOnly, "delete")(p.write))
	routes.Handle("GET /team", require(roleOnly, "team")(p.team))
	routes.Handle("POST /team", require(roleOnly, "team")(p.change))
	routes.Handle("PUT /team", require(roleOnly, "team")(p.change))
	routes.Handle("POST /team/signout", require(roleOnly, "team")(p.endSessions))
	routes.Handle("GET /audit", require(roleOnly, "audit")(p.audit))
	routes.Handle("GET /profiles", require(roleOnly, "team")(p.profiles))
	routes.Handle("POST /profiles", require(roleOnly, "team")(p.addProfile))
	if p.suite != nil {
		routes.Handle("GET /access", require(roleOnly, "team")(p.getAccess))
		routes.Handle("PUT /access", require(roleOnly, "team")(p.saveAccess))
		routes.Handle("GET /overview", require(roleOnly, "audit")(p.suite.overview))
	}
	routes.Handle("GET /stats", require(roleOnly, "audit")(p.stats))
	routes.Handle("GET /links/{id}", require(roleOnly, "read")(p.relations))
	routes.Handle("PUT /links/{id}", require(roleOnly, "write")(p.relations))
	routes.Handle("POST /import", require(roleOnly, "import", "write")(p.importRows))
	routes.Handle("GET /export", require(roleOnly, "export")(p.exportRows))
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
		var before snapshot
		if p.flow == nil {
			if err := p.lock(tx, r); err != nil {
				return err
			}
		} else {
			if r.Method == "DELETE" {
				return errFlow
			}
			id, ok := positiveID(r.Param)
			if !ok {
				return errRejected
			}
			var err error
			before, err = p.snapshot(ctx, tx, id)
			if err != nil {
				return err
			}
			if !matchesVersion(r, before.version) {
				return errStale
			}
			if before.state != p.flow.Initial {
				return errFlow
			}
			if err = p.available(ctx, tx, id); err != nil {
				return err
			}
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
		if p.flow != nil {
			if err := p.checkEdit(ctx, tx, before); err != nil {
				return err
			}
			if err := p.recordEvent(ctx, tx, before, "edit", before.state, "applied", nil); err != nil {
				return err
			}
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
func parseFilters(raw string, extra ...string) (url.Values, bool) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, false
	}
	for k, v := range q {
		if len(v) != 1 || len(v[0]) > 160 || (k != "q" && k != "field" && k != "value" && !slices.Contains(extra, k)) {
			return nil, false
		}
	}
	return q, true
}

func (p *Panel) hasColumn(name string) bool {
	return name == "id" || slices.ContainsFunc(p.fields, func(f Field) bool { return f.Name == name })
}

// selection keeps the report, browser and page export on identical predicates.
func (p *Panel) selection(q url.Values, args []any) (string, []any, bool) {
	sqlText := ` FROM "` + p.name + `" WHERE true`
	if p.grant != nil && len(p.grant.IDs) > 0 {
		args = append(args, "{"+strings.Join(p.grant.IDs, ",")+"}")
		sqlText += " AND id=ANY($" + strconv.Itoa(len(args)) + "::bigint[])"
	}
	if field := q.Get("field"); field != "" {
		if !p.hasColumn(field) {
			return "", nil, false
		}
		args = append(args, q.Get("value"))
		sqlText += ` AND "` + field + `"::text=$` + strconv.Itoa(len(args))
	} else if q.Get("value") != "" {
		return "", nil, false
	}
	if q.Get("q") != "" {
		cols := []string{"id::text"}
		for _, f := range p.fields {
			cols = append(cols, `"`+f.Name+`"::text`)
		}
		args = append(args, q.Get("q"))
		sqlText += ` AND strpos(lower(concat_ws(' ',` + strings.Join(cols, ",") + `)),lower($` + strconv.Itoa(len(args)) + `::text))>0`
	}
	return sqlText, args, true
}

func (p *Panel) query(raw string) (string, []any, bool) {
	q, ok := parseFilters(raw, "sort", "dir", "page")
	if !ok {
		return "", nil, false
	}
	var err error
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
	if !p.hasColumn(sort) {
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
	from, args, ok := p.selection(q, []any{page * 10})
	if !ok {
		return "", nil, false
	}
	sqlText := "SELECT id,xmin::text" + from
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
