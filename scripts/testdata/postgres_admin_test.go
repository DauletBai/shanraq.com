// Copied into the generated panel only in the disposable integration cluster.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	model "example.com/integration/internal/products"
	shnrq "shanraq.com"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource"
	"shanraq.com/resource/admin"
)

func TestPostgresAdmin(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("pgx", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key := make([]byte, 32)
	rand.Read(key)
	// Extra nullable columns exercise reporting without changing the generated CRUD contract.
	if _, err := db.ExecContext(ctx, "ALTER TABLE products ADD COLUMN placed_at timestamptz, ADD COLUMN weight numeric"); err != nil {
		t.Fatal(err)
	}
	columns := append(fields, admin.Field{Name: "placed_at", Kind: "datetime", Nullable: true}, admin.Field{Name: "weight", Kind: "decimal", Nullable: true})
	panel, err := admin.NewPanel(db, key, "products", columns,
		func(tx *sql.Tx, allow resource.Policy) shnrq.Resource {
			return model.Service(model.Postgres{DB: tx}, allow).Actions()
		},
		func(ctx context.Context, tx *sql.Tx, ids []int64) ([]model.Model, error) {
			return (model.Postgres{DB: tx}).GetMany(ctx, ids)
		})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE products_labels(owner_id bigint REFERENCES products(id) ON DELETE CASCADE, target_id bigint, PRIMARY KEY(owner_id,target_id))"); err != nil {
		t.Fatal(err)
	}
	if err := panel.Workspace("", []admin.Field{{Name: "labels", Kind: "many", Target: "tags"}}); err != nil {
		t.Fatal(err)
	}
	const password = "a long test passphrase"
	if err := panel.Bootstrap(ctx, "reader", password); err != nil {
		t.Fatal(err)
	}
	if panel.Bootstrap(ctx, "reader", "a different long passphrase") == nil {
		t.Fatal("duplicate owner accepted")
	}
	var hash string
	if err := db.QueryRowContext(ctx, "SELECT password_hash FROM shanraq.accounts WHERE username='reader'").Scan(&hash); err != nil || hash != "test" {
		t.Fatal("public account changed", err)
	}
	// Simulate an installation with accounts but without a workspace binding.
	if _, err := db.ExecContext(ctx, "ALTER TABLE shanraq_admin.workspace RENAME TO previous_workspace"); err != nil {
		t.Fatal(err)
	}
	if _, err := panel.Handler(); err == nil {
		t.Fatal("unbound workspace served before upgrade")
	}
	for range 2 {
		if err := panel.Upgrade(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h, err := panel.Handler()
	if err != nil {
		t.Fatal(err)
	}
	// A handler must not start serving a different configuration after verification.
	if err := panel.Workspace("other", nil); err != nil {
		t.Fatal(err)
	}
	var cookie, version string
	request := func(method, path, body string, want int) *web.Response {
		t.Helper()
		u, err := url.Parse("https://admin.test" + path)
		if err != nil {
			t.Fatal(err)
		}
		r := web.RequestForTest(ctx, method, u, []byte(body))
		r.Header.Set("Origin", "https://admin.test")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Shanraq-Request", "1")
		if version != "" {
			r.Header.Set("If-Match", version)
		}
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		w := web.NewResponse("test")
		h(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, expected %d", method, path, w.Code, want)
		}
		if c := w.Header().Get("Set-Cookie"); c != "" {
			cookie, _, _ = strings.Cut(c, ";")
		}
		return w
	}
	request("POST", "/auth/login", `{"username":"reader","password":"a long test passphrase"}`, 204)
	request("GET", "/auth/security", "", 200)
	request("GET", "/records", "", 403)
	request("GET", "/report", "", 403)
	request("GET", "/team", "", 403)
	request("GET", "/audit", "", 403)
	if _, err := db.ExecContext(ctx, "ALTER TABLE shanraq_admin.audit ADD CONSTRAINT reject_next CHECK (target='reader')"); err != nil {
		t.Fatal(err)
	}
	if panel.Bootstrap(ctx, "second", password) == nil {
		t.Fatal("owner creation succeeded without audit")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM shanraq_admin.accounts WHERE username='second'").Scan(&count); err != nil || count != 0 {
		t.Fatal("owner creation was not rolled back", err)
	}

	w := request("POST", "/auth/mfa/start", `{"password":"a long test passphrase"}`, 200)
	enrollment, confirmation, secondCode := enrollmentCodes(t, w.Body.Bytes())
	request("POST", "/auth/mfa/confirm", fmt.Sprintf(`{"ticket":%q,"code":%q}`, enrollment, confirmation), 200)
	request("GET", "/records", "", 401)
	request("POST", "/auth/login", fmt.Sprintf(`{"username":"reader","password":%q,"code":%q}`, password, secondCode), 204)
	const body = `{"name":"Audit check","price_tiyn":9007199254740993,"active":true}`
	request("POST", "/records", body, 500)
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM products WHERE name='Audit check'").Scan(&count); err != nil || count != 0 {
		t.Fatal("product creation was not rolled back", err)
	}
	if _, err := db.ExecContext(ctx, "ALTER TABLE shanraq_admin.audit DROP CONSTRAINT reject_next"); err != nil {
		t.Fatal(err)
	}
	request("POST", "/records", body, 201)
	w = request("GET", "/records?field=name&value=Audit+check&sort=price_tiyn&dir=desc", "", 200)
	if !strings.Contains(w.Body.String(), "9007199254740993") {
		t.Fatal("missing product or incorrect price")
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM shanraq_admin.audit WHERE action='POST' AND actor='reader'").Scan(&count); err != nil || count != 1 {
		t.Fatal("expected one committed record change", err)
	}
	var rows []map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatal(err)
	}
	path := "/records/" + rows[0]["id"]
	request("PUT", path, body, 412)
	version = strconv.Quote(rows[0]["_version"])
	link := "/links/" + rows[0]["id"] + "?field=labels"
	request("PUT", link, `{"before":[],"ids":["2","1"]}`, 204)
	request("PUT", link, `{"before":[],"ids":["3"]}`, 412)
	if got := request("GET", link, "", 200).Body.String(); strings.TrimSpace(got) != `["1","2"]` {
		t.Fatal(got)
	}
	request("PUT", link, `{"before":["1","2"],"ids":["2"]}`, 204)
	request("PUT", link, `{"before":["2"],"ids":[]}`, 204)
	request("PUT", path, body, 200)
	request("PUT", path, body, 412)
	request("DELETE", path, "", 412)
	request("PUT", "/team", `{"username":"reader","role":"viewer","disabled":true}`, 400)
	request("POST", "/team", `{"username":"peer","role":"owner","password":"a long test passphrase"}`, 403)
	request("POST", "/profiles", `{"name":"bad","grants":["team"]}`, 400)
	request("POST", "/profiles", `{"name":"sales","grants":["export"]}`, 204)
	request("POST", "/profiles", `{"name":"sales","grants":["audit"]}`, 409)
	request("POST", "/team", `{"username":"junior","role":"sales","password":"a long test passphrase"}`, 204)
	request("POST", "/team/signout", `{"username":"reader"}`, 400)
	request("POST", "/team/signout", `{"username":"missing"}`, 403)
	request("GET", "/team", "", 200)
	request("GET", "/stats", "", 200)
	request("POST", "/import", "["+body+",{}]", 422)
	w = request("GET", "/export?field=name&value=Audit+check", "", 200)
	if strings.Count(w.Body.String(), "9007199254740993") != 1 || strings.Contains(w.Body.String(), `"id"`) {
		t.Fatal("unexpected export after failed import", w.Body.String())
	}
	request("POST", "/import", w.Body.String(), 201)
	ownerCookie := cookie
	cookie = ""
	request("POST", "/auth/login", `{"username":"junior","password":"a long test passphrase"}`, 204)
	request("GET", "/auth/security", "", 200)
	pendingCookie := cookie
	cookie = ownerCookie
	// An audit failure must also roll back session revocation.
	if _, err := db.ExecContext(ctx, "ALTER TABLE shanraq_admin.audit ADD CONSTRAINT block_signout CHECK (action <> 'signout')"); err != nil {
		t.Fatal(err)
	}
	request("POST", "/team/signout", `{"username":"junior"}`, 500)
	if _, err := db.ExecContext(ctx, "ALTER TABLE shanraq_admin.audit DROP CONSTRAINT block_signout"); err != nil {
		t.Fatal(err)
	}
	cookie = pendingCookie
	request("GET", "/auth/security", "", 200)
	cookie = ownerCookie
	request("POST", "/team/signout", `{"username":"junior"}`, 204)
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM shanraq_admin.audit WHERE action='signout' AND actor='reader' AND target='junior'").Scan(&count); err != nil || count != 1 {
		t.Fatal("expected one session revocation event", err)
	}
	cookie = pendingCookie
	request("GET", "/auth/security", "", 401)
	cookie = ""
	request("POST", "/auth/login", `{"username":"junior","password":"a long test passphrase"}`, 204)
	w = request("POST", "/auth/mfa/start", `{"password":"a long test passphrase"}`, 200)
	enrollment, confirmation, secondCode = enrollmentCodes(t, w.Body.Bytes())
	request("POST", "/auth/mfa/confirm", fmt.Sprintf(`{"ticket":%q,"code":%q}`, enrollment, confirmation), 200)
	request("POST", "/auth/login", fmt.Sprintf(`{"username":"junior","password":%q,"code":%q}`, password, secondCode), 204)
	request("GET", "/export", "", 200)
	request("GET", "/report?group=name", "", 400)
	request("GET", "/report?sum=active", "", 400)
	if _, err := db.ExecContext(ctx, "INSERT INTO products(name,price_tiyn,active) SELECT 'Report check',9007199254740993,i<=11 FROM generate_series(1,13) i"); err != nil {
		t.Fatal(err)
	}
	type aggregate struct {
		Group           *string
		Records, Values string
		Sum             *string
	}
	var report struct {
		Total     aggregate
		Groups    []aggregate
		Truncated bool
	}
	w = request("GET", "/report?group=active&sum=price_tiyn&q=CHECK&field=name&value=Report+check", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || report.Total.Records != "13" ||
		report.Total.Values != "13" || report.Total.Sum == nil || *report.Total.Sum != "117093590311632909" ||
		report.Truncated || len(report.Groups) != 2 || report.Groups[0].Group == nil || *report.Groups[0].Group != "true" ||
		report.Groups[0].Records != "11" || report.Groups[1].Records != "2" {
		t.Fatal("unexpected filtered report", err, w.Body.String())
	}
	w = request("GET", "/report?q=nomatchesforthetest&sum=price_tiyn", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || report.Total.Records != "0" ||
		report.Total.Sum != nil || len(report.Groups) != 0 {
		t.Fatal("unexpected empty report", err, w.Body.String())
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO products(name,price_tiyn,active,placed_at,weight)
		VALUES ('Calendar',1,true,NULL,NULL),('Calendar',1,true,'2026-02-01 01:00+05',0.000000000000000001),('Calendar',1,true,'2026-01-15 12:00+00',-0.000000000000000001)`); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/report?group=placed_at&sum=weight&field=name&value=Calendar", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || len(report.Groups) != 2 ||
		report.Total.Records != "3" || report.Total.Values != "2" || report.Total.Sum == nil || *report.Total.Sum != "0.000000000000000000" ||
		report.Groups[0].Group == nil || *report.Groups[0].Group != "2026-01" || report.Groups[0].Records != "2" ||
		report.Groups[1].Group != nil || report.Groups[1].Sum != nil || report.Groups[1].Records != "1" {
		t.Fatal("unexpected calendar report", err, w.Body.String())
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO products(name,price_tiyn,active,placed_at)
		SELECT 'Timeline',1,true,'2024-01-15 00:00+00'::timestamptz+i*interval '1 month' FROM generate_series(0,21) i`); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/report?group=placed_at&q=Timeline", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || !report.Truncated || len(report.Groups) != 20 ||
		report.Total.Records != "22" || report.Groups[0].Group == nil || *report.Groups[0].Group != "2025-10" {
		t.Fatal("unexpected limited report", err, w.Body.String())
	}
	for _, path := range []string{"/team", "/profiles", "/stats", "/audit"} {
		request("GET", path, "", 403)
	}
	request("POST", "/import", "["+body+"]", 403)
	request("PUT", link, `{"before":[],"ids":["2"]}`, 403)
	request("POST", "/records", body, 403)
	request("PUT", path, body, 403)
	request("DELETE", path, "", 403)
	request("POST", "/team/signout", `{"username":"junior"}`, 403)
	juniorCookie := cookie
	cookie = ownerCookie
	request("PUT", "/team", `{"username":"junior","role":"viewer","disabled":false}`, 204)
	cookie = juniorCookie
	request("GET", "/export", "", 401)
	request("GET", "/report", "", 401)
	cookie = ownerCookie
	w = request("GET", "/records?field=name&value=Audit+check", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != 2 {
		t.Fatal("expected original and imported records", err)
	}
	version = strconv.Quote(rows[0]["_version"])
	path = "/records/" + rows[0]["id"]
	request("DELETE", path, "", 204)
	request("DELETE", path, "", 404)
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM shanraq_admin.audit WHERE action='DELETE' AND actor='reader' AND target=$1", rows[0]["id"]).Scan(&count); err != nil || count != 1 {
		t.Fatal("expected one committed deletion", err)
	}
	other := *panel
	if err := other.Workspace("another", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ServeWorkspace(ctx); err == nil {
		t.Fatal("workspace mismatch allowed")
	}
	if err := other.Bootstrap(ctx, "another", password); err == nil {
		t.Fatal("cross-workspace bootstrap allowed")
	}
}
