// Run against the two-company example after the directory import.
package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/sales-desk/internal/customers/desk"
	orders "example.com/sales-desk/internal/orders/desk"
	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource/admin"
)

func TestWorkspaceAccessLifecycle(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("pgx", os.Getenv("ADMIN_ALPHA_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key, err := hex.DecodeString(os.Getenv("ADMIN_ALPHA_SECURITY_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	customers, err := desk.Workspace(db, key, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	sales, err := orders.Workspace(db, key, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := admin.NewSuite("sales-desk", sales, customers)
	if err != nil {
		t.Fatal(err)
	}
	if err := suite.Bootstrap(ctx, "seller", "test workspace password alpha"); !errors.Is(err, auth.ErrUserExists) {
		t.Fatalf("duplicate owner: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := suite.ServeWorkspace(stopped); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled workspace: %v", err)
	}
	if err := suite.InstallAccess(ctx); err != nil {
		t.Fatal(err)
	}
	c := auth.OpenIDConfig{Issuer: "https://id.example", ClientID: "desk", ClientSecret: "fixture", AuthorizationEndpoint: "https://id.example/auth", TokenEndpoint: "https://id.example/token", RedirectURI: "https://alpha.localhost:18444/auth/oidc/callback", JWKSURI: "https://id.example/keys"}
	if _, err := suite.ServeWorkspace(ctx); err != nil {
		t.Fatal(err)
	}
	foreign := c
	foreign.RedirectURI = "https://beta.localhost:18444/auth/oidc/callback"
	if _, err := suite.ServeWithDirectory(ctx, foreign); err == nil {
		t.Fatal("accepted callback for beta")
	}
	if _, err := suite.ServeWithOpenID(ctx, foreign); err == nil {
		t.Fatal("accepted callback for beta")
	}
	h, err := suite.ServeWithDirectory(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	other := c
	other.ClientID = "another"
	if _, err := suite.ServeWithDirectory(ctx, other); err == nil {
		t.Fatal("accepted different directory")
	}
	active := true
	const pass = "a long test passphrase"
	change := admin.DirectoryChange{Subject: "a2", Username: "clerk", Version: 1, Role: "viewer", Active: &active, InitialPassword: pass}
	syncStaff := func(tenant string, valid bool, changes ...admin.DirectoryChange) {
		t.Helper()
		err := suite.SyncDirectory(ctx, c, admin.DirectoryBatch{Tenant: tenant, Issuer: c.Issuer, ClientID: c.ClientID, Changes: changes})
		if (err == nil) != valid {
			t.Fatalf("sync %s: %v, want success=%t", tenant, err, valid)
		}
	}
	inactive := false
	invalid := change
	invalid.Active = &inactive
	syncStaff("alpha", false, invalid)
	syncStaff("beta", false, change)
	syncStaff("alpha", false, change, change)
	syncStaff("alpha", true, change)
	syncStaff("alpha", true, change)
	var id int64
	if err := db.QueryRowContext(ctx, "INSERT INTO customers(name,email) VALUES ('Visible','hidden@example.test') RETURNING id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO customers(name,email) VALUES ('Secret','secret@example.test')"); err != nil {
		t.Fatal(err)
	}
	model := "customers"
	var cookie string
	serve := func(method, path, body string) *web.Response {
		t.Helper()
		u, err := url.Parse("https://alpha.localhost:18444" + path)
		if err != nil {
			t.Fatal(err)
		}
		r := web.RequestForTest(ctx, method, u, []byte(body))
		r.Header.Set("Origin", "https://alpha.localhost:18444")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Shanraq-Request", "1")
		r.Header.Set("X-Shanraq-Model", model)
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		w := web.NewResponse("test")
		h(w, r)
		return w
	}
	request := func(method, path, body string, want int) *web.Response {
		t.Helper()
		w := serve(method, path, body)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, expected %d", method, path, w.Code, want)
		}
		if c := w.Header().Get("Set-Cookie"); c != "" {
			cookie, _, _ = strings.Cut(c, ";")
		}
		return w
	}

	login := func(user, password string) string {
		cookie = ""
		request("POST", "/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, user, password), 204)
		request("GET", "/records", "", 403)
		w := request("POST", "/auth/mfa/start", fmt.Sprintf(`{"password":%q}`, password), 200)
		enrollment, confirmation, secondCode := enrollmentCodes(t, w.Body.Bytes())
		request("POST", "/auth/mfa/confirm", fmt.Sprintf(`{"ticket":%q,"code":%q}`, enrollment, confirmation), 200)
		request("GET", "/records", "", 401)
		request("POST", "/auth/login", fmt.Sprintf(`{"username":%q,"password":%q,"code":%q}`, user, password, secondCode), 204)
		return cookie
	}
	owner := login("seller", "test workspace password alpha")
	request("GET", "/records?sort=name&dir=asc", "", 200)
	request("GET", "/records?sort=unknown", "", 400)
	request("GET", "/links/1?field=absent", "", 404)
	model = "orders"
	request("GET", "/references/unknown", "", 404)
	request("GET", "/references/customer_id?q=zero", "", 400)
	ids := request("GET", "/references/customer_id?q="+fmt.Sprint(id), "", 200).Body.String()
	if !strings.Contains(ids, fmt.Sprintf(`"%d"`, id)) {
		t.Fatalf("missing customer in %s", ids)
	}
	request("GET", "/workflow/invalid", "", 400)
	request("GET", "/snapshot/invalid", "", 400)
	request("GET", "/snapshot/1234", "", 404)
	request("POST", "/notices/invalid", "{}", 400)
	request("POST", "/workflow/invalid", `{"action":"move","to":"paid"}`, 400)
	for _, body := range []string{`{"extra":true}`, `{"action":"move"}`, `{"action":"approve"}`, `{"action":"invalid"}`} {
		request("POST", "/workflow/1", body, 400)
	}
	model = "customers"
	member := login("clerk", pass)
	request("GET", "/records", "", 403)
	cookie = owner
	request("GET", "/model", "", 200)
	request("GET", "/overview", "", 200)
	const local = `{"username":"localstaff","role":"viewer","password":"a long test passphrase","fullRole":true}`
	request("POST", "/team", strings.Replace(local, "a long test passphrase", "short", 1), 422)
	request("POST", "/team", local, 204)
	request("POST", "/team", local, 409)
	for _, disabled := range []bool{false, true, false} {
		request("PUT", "/team", fmt.Sprintf(`{"username":"localstaff","role":"editor","disabled":%t}`, disabled), 204)
	}
	request("POST", "/profiles", `{"name":"accounts","grants":["export"]}`, 204)
	if !strings.Contains(request("GET", "/profiles", "", 200).Body.String(), "accounts") {
		t.Fatal("missing role")
	}
	if !strings.Contains(request("GET", "/audit", "", 200).Body.String(), "localstaff") {
		t.Fatal("missing account audit")
	}
	request("GET", "/team", "", 200)
	request("GET", "/access?user=clerk", "", 200)
	request("GET", "/access?user=absent", "", 404)
	request("PUT", "/team", `{"username":"staff1","role":"editor","disabled":false}`, 403)
	grant := fmt.Sprintf(`{"username":"clerk","revision":1,"department":"Sales","manager":"seller","policy":{"sections":[{"model":"customers","fields":["name"],"ids":["%d"]}]}}`, id)
	request("PUT", "/access", strings.Replace(grant, `["name"]`, `["name","name"]`, 1), 400)
	request("PUT", "/access", strings.Replace(grant, "seller", "nobody", 1), 422)
	request("PUT", "/access", strings.Replace(grant, "clerk", "missing", 1), 404)
	request("PUT", "/access", strings.Replace(grant, `"model"`, `"until":"2001-01-01T00:00:00Z","model"`, 1), 422)
	request("PUT", "/access", grant, 204)
	request("PUT", "/access", grant, 412)
	cookie = member
	request("GET", "/model", "", 200)
	rows := request("GET", "/records", "", 200).Body.String()
	if !strings.Contains(rows, "Visible") || strings.Contains(rows, "Secret") || strings.Contains(rows, "hidden@example.test") {
		t.Fatalf("row or field restriction failed: %s", rows)
	}
	for _, path := range []string{"/report", "/export", "/team", "/overview"} {
		request("GET", path, "", 403)
	}
	request("POST", "/records", "{}", 403)
	model = "orders"
	request("GET", "/records", "", 403)
	model = "customers"
	cookie = owner
	request("PUT", "/access", `{"username":"clerk","revision":2,"policy":{"fullRole":true}}`, 204)
	cookie = member
	if !strings.Contains(request("GET", "/records", "", 200).Body.String(), "Secret") {
		t.Fatal("role not restored")
	}
	cookie = owner
	request("PUT", "/access", `{"username":"clerk","revision":3,"policy":{"sections":[]}}`, 204)
	cookie = member
	request("GET", "/records", "", 403)
	change.InitialPassword = ""
	change.Role = "editor"
	syncStaff("alpha", false, change)
	change.Version = 2
	change.InitialPassword = pass
	syncStaff("alpha", false, change)
	change.InitialPassword = ""
	duplicate := change
	duplicate.Subject = "conflict"
	duplicate.InitialPassword = pass
	syncStaff("alpha", false, change, duplicate)
	var version int64
	if err := db.QueryRowContext(ctx, "SELECT version FROM shanraq_admin.directory WHERE subject='a2'").Scan(&version); err != nil || version != 1 {
		t.Fatalf("partial update: %d %v", version, err)
	}
	syncStaff("alpha", true, change)
	change.Version = 1
	syncStaff("alpha", false, change)
	active = false
	change.Version = 3
	syncStaff("alpha", true, change)
	cookie = member
	request("GET", "/records", "", 401)
	active = true
	change.Version = 4
	syncStaff("alpha", true, change)
	cookie = member
	request("GET", "/records", "", 401)
	cookie = owner
	delegated := strings.Replace(grant, `"revision":1`, `"revision":4`, 1)
	delegated = strings.Replace(delegated, `"model"`, fmt.Sprintf(`"until":%q,"model"`, time.Now().UTC().Add(time.Hour).Format(time.RFC3339)), 1)
	request("PUT", "/access", delegated, 204)

	// Simulate a missing relation on the disposable database, then verify recovery.
	outage := func(table string, paths ...string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, "ALTER TABLE "+table+" RENAME TO offline"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			schema, name, ok := strings.Cut(table, ".")
			if !ok {
				schema, name = "public", table
			}
			if _, err := db.ExecContext(ctx, "ALTER TABLE "+schema+".offline RENAME TO "+name); err != nil {
				t.Fatal(err)
			}
		}()
		if table == "shanraq_admin.staff" {
			if _, err := suite.ServeWorkspace(ctx); err == nil {
				t.Fatal("workspace started without access policies")
			}
			if _, err := suite.ServeWithOpenID(ctx, c); err == nil {
				t.Fatal("OpenID started without access policies")
			}
		}
		for _, path := range paths {
			w := request("GET", path, "", 500)
			if strings.Contains(w.Body.String(), table) || strings.Contains(w.Body.String(), "SQLSTATE") {
				t.Fatal("leaked storage details")
			}
		}
	}
	outage("customers", "/records", "/overview", "/report")
	request("GET", "/records", "", 200)
	outage("shanraq_admin.profiles", "/profiles")
	outage("shanraq_admin.audit", "/audit")
	outage("shanraq_admin.staff", "/access?user=clerk")
	request("GET", "/access?user=clerk", "", 200)
	model = "orders"
	outage("customers", "/references/customer_id")
	request("GET", "/references/customer_id", "", 200)
}
