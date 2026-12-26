package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	shnrq "shanraq.com"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource"
)

func TestPanelQuery(t *testing.T) {
	p := Panel{name: "products", fields: []Field{{Name: "price"}, {Name: "name"}}}
	for _, raw := range []string{"q=bad%", "page=-1", "page=100001", "sort=missing", "field=name&field=id", "field=missing", "dir=sideways", "value=2", "limit=1000", "sort=name%22", "q=" + strings.Repeat("x", 161)} {
		if _, _, ok := p.query(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
	q, args, ok := p.query("q=hello%25&field=price&value=953&sort=name&dir=desc&page=1")
	if !ok || strings.Contains(q, "953") || strings.Contains(q, "hello") || !strings.Contains(q, `ORDER BY "name" DESC NULLS LAST,id ASC LIMIT 11 OFFSET $1`) || len(args) != 3 || args[0] != 10 || args[1] != "953" || args[2] != "hello%" {
		t.Fatal(q, args)
	}
}

func TestPanelBoundary(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	makePanel := func(name string, f Field) (*Panel, error) {
		return NewPanel(&sql.DB{}, key, name, []Field{f}, func(*sql.Tx, resource.Policy) shnrq.Resource { t.Fatal("unauthorized action"); return shnrq.Resource{} }, func(context.Context, *sql.Tx, []int64) ([]string, error) {
			t.Fatal("unauthorized load")
			return nil, nil
		})
	}
	for _, f := range []Field{{Name: "id"}, {Name: "title", Target: "x.y"}, {Name: "bad name"}} {
		if _, err := makePanel("products", f); err == nil {
			t.Fatal(f)
		}
	}
	p, err := makePanel("products", Field{Name: "price"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.handler()
	if err != nil {
		t.Fatal(err)
	}
	for route, want := range map[string]int{"GET /": 200, "GET /model": 401, "GET /records": 401, "GET /team": 401, "GET /audit": 401, "GET /references/price": 401,
		"GET /export": 401, "POST /import": 403, "GET /profiles": 401, "POST /profiles": 403,
		"GET /report": 401, "GET /stats": 401, "GET /links/1": 401, "PUT /links/1": 403,
		"POST /auth/register": 404, "POST /records": 403, "PUT /team": 403, "DELETE /records/1": 403} {
		method, path, _ := strings.Cut(route, " ")
		r := web.RequestForTest(t.Context(), method, &url.URL{Host: "example.org", Path: path}, nil)
		r.Header.Set("Content-Type", "application/json")
		w := web.NewResponse("test")
		h(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(route, w.Code)
		}
	}
}

func TestWorkspaceHosts(t *testing.T) {
	mark := func(name string) web.Handler {
		return func(w *web.Response, r *web.Request) { w.Write([]byte(name)) }
	}
	for _, bad := range []map[string]web.Handler{
		{}, {"alpha": nil}, {"": mark("default"), "alpha": mark("alpha")}, {"a.b": mark("invalid")},
	} {
		if _, _, err := WorkspaceHosts(bad); err == nil {
			t.Fatal("accepted invalid hosts")
		}
	}
	hosts, h, err := WorkspaceHosts(map[string]web.Handler{"alpha": mark("a"), "beta": mark("b")})
	if err != nil || len(hosts) != 2 {
		t.Fatal(hosts, err)
	}
	for host, want := range map[string]string{"alpha.localhost:18444": "a", "beta.localhost:18444": "b", "localhost:18444": "", "alpha.localhost:18445": "", "other.localhost:18444": ""} {
		r := web.RequestForTest(t.Context(), "GET", &url.URL{Host: host, Path: "/"}, nil)
		w := web.NewResponse("test")
		h(w, r)
		if want == "" && w.Code != 404 || want != "" && (w.Code != 200 || w.Body.String() != want) {
			t.Error(host, w.Code, w.Body)
		}
	}
}

func TestWorkspacePermissionsAndLinks(t *testing.T) {
	for _, bad := range []profile{
		{"owner", []string{"write"}}, {"staff", []string{"team"}}, {"sales", []string{"import"}},
		{"guest", []string{"delete"}}, {"staff", []string{"profile.root"}}, {"staff", []string{"audit", "audit"}},
	} {
		if bad.valid() {
			t.Fatal(bad)
		}
	}
	if !(profile{"staff", []string{"write", "import", "audit"}}).valid() {
		t.Fatal("valid grants rejected")
	}
	for _, ids := range [][]string{nil, {"0"}, {"1", "1"}, {"01"}, {"+2"}, {"9223372036854775808"}} {
		if validIDs(ids) {
			t.Fatal(ids)
		}
	}
	if !validIDs([]string{}) || !validIDs([]string{"1", "9223372036854775807"}) {
		t.Fatal("valid links rejected")
	}
}

func TestPanelMetadataSnapshot(t *testing.T) {
	fields := []Field{{Name: "state", Options: []string{"pending", "paid"}}}
	p := Panel{name: "orders", fields: cloneFields(fields)}
	fields[0].Options[0] = "changed"
	link := Field{Name: "labels", Kind: "many", Target: "tags"}
	links := []Field{link}
	if err := p.Workspace("alpha", links); err != nil {
		t.Fatal(err)
	}
	links[0].Name = "changed"
	for _, bad := range [][]Field{{link, link}, {{Name: "state", Kind: "many", Target: "tags"}}, {{Name: "labels", Kind: "many", Target: "bad.name"}}, {{Name: "labels", Kind: "one", Target: "tags"}}} {
		if p.Workspace("beta", bad) == nil {
			t.Fatal(bad)
		}
	}
	if p.Workspace("INVALID", nil) == nil || p.workspace != "alpha" || p.links[0].Name != "labels" || p.fields[0].Options[0] != "pending" {
		t.Fatal("configuration changed")
	}
	if _, err := p.Handler(); err == nil {
		t.Fatal("named workspace accepted as single company")
	}
	if p.Upgrade(t.Context()) == nil {
		t.Fatal("named workspace allowed single database upgrade")
	}
}

func TestPanelPageAndExport(t *testing.T) {
	p := Panel{name: "orders"}
	row := `{"id":9223372036854775807,"total":9007199254740993,"note":null}`
	data := []byte("[" + strings.Repeat(row+",", 10) + `{"id":11,"note":"next page"}]`)
	versions := make([]string, 11)
	versions[0] = "2491"
	w := web.NewResponse("test")
	p.sendPage(w, data, versions, false)
	var page []map[string]string
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page) != 11 || page[0]["_version"] != "2491" || page[0]["id"] != "9223372036854775807" || page[0]["note"] != "null" {
		t.Fatal(w.Body)
	}
	w = web.NewResponse("test")
	p.sendPage(w, data, versions, true)
	var exported []map[string]json.RawMessage
	if json.Unmarshal(w.Body.Bytes(), &exported) != nil || len(exported) != 10 || w.Header().Get("Content-Disposition") != `attachment; filename="orders.json"` {
		t.Fatal(w.Body)
	}
	for _, record := range exported {
		if len(record) != 2 || string(record["total"]) != "9007199254740993" || string(record["note"]) != "null" {
			t.Fatal(record)
		}
	}
	for raw, status := range map[string]int{"[": 500, "[]": 500, `[{"note":"` + strings.Repeat("s", 65536) + `"}]`: 413} {
		w = web.NewResponse("test")
		p.sendPage(w, []byte(raw), versions[:1], true)
		if w.Code != status || w.Header().Get("Content-Disposition") != "" {
			t.Fatal(w.Code)
		}
	}
}

func TestPanelRejectsInvalidImportBeforeDatabase(t *testing.T) {
	p := Panel{}
	for _, raw := range []string{"null", "{}", "[]", "[", "[" + strings.Repeat("{},", 100) + "{}]", strings.Repeat(" ", 65536) + "[{}]"} {
		r := web.RequestForTest(t.Context(), "POST", &url.URL{Path: "/import"}, []byte(raw))
		w := web.NewResponse("test")
		p.importRows(w, r)
		if w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
}

func TestPanelWriteFailures(t *testing.T) {
	for err, status := range map[error]int{errStale: 412, sql.ErrNoRows: 404, errRejected: 400, errors.New("private backend detail"): 500} {
		w := web.NewResponse("test")
		writeError(w, err)
		if w.Code != status || strings.Contains(w.Body.String(), "private backend detail") {
			t.Fatal(w.Code, w.Body)
		}
	}
}

func TestReportSelection(t *testing.T) {
	p := Panel{name: "orders", fields: []Field{
		{Name: "status", Kind: "enum"}, {Name: "placed", Kind: "datetime"},
		{Name: "paid", Kind: "date"}, {Name: "amount", Kind: "money"},
		{Name: "quantity", Kind: "decimal"}, {Name: "notes", Kind: "string"},
		{Name: "client", Kind: "ref"},
	}}
	for _, raw := range []string{"page=0", "sort=status", "tenant=other", "group=id", "group=notes", "group=client", "sum=client", "sum=amount&sum=quantity", "group=paid&group=placed", "sum=missing", "group=unknown", "field=bad", "value=1", "q=%", "q=" + strings.Repeat("a", 161)} {
		if _, _, ok := p.reportQuery(raw); ok {
			t.Errorf("accepted %s", raw)
		}
	}
	for raw, want := range map[string]string{
		"":                          "NULL::numeric AS amount",
		"group=status&sum=amount":   `"amount" AS amount`,
		"group=placed&sum=quantity": `to_char("placed" AT TIME ZONE 'UTC', 'YYYY-MM')`,
		"group=paid":                `to_char("paid", 'YYYY-MM')`,
	} {
		query, args, ok := p.reportQuery(raw + "&q=Winter&field=status&value=closed")
		if !ok || len(args) != 2 || args[0] != "closed" || args[1] != "Winter" || strings.Contains(query, "Winter") ||
			!strings.Contains(query, want) || !strings.Contains(query, `"status"::text=$1`) || !strings.Contains(query, "lower($2::text)") {
			t.Error(query, args)
		}
	}
}
