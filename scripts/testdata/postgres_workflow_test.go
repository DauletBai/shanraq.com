// Copied into the generated panel only in the disposable integration cluster.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	model "example.org/orderdesk/internal/orders"
	shnrq "shanraq.com"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource"
	"shanraq.com/resource/admin"
)

func TestOrderWorkflow(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("pgx", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newPanel := func(db *sql.DB) *admin.Panel {
		t.Helper()
		key := make([]byte, 32)
		rand.Read(key)
		panel, err := admin.NewPanel(db, key, "orders", fields,
			func(tx *sql.Tx, allow resource.Policy) shnrq.Resource {
				return model.Service(model.Postgres{DB: tx}, allow).Actions()
			},
			func(ctx context.Context, tx *sql.Tx, ids []int64) ([]model.Model, error) {
				return (model.Postgres{DB: tx}).GetMany(ctx, ids)
			})
		if err != nil {
			t.Fatal(err)
		}

		return panel
	}
	panel := newPanel(db)
	plain := *panel
	if err := panel.Tasks(tasks...); err != nil {
		t.Fatal(err)
	}
	// Exercise a named fallback on the conditional second level.
	spec := *workflow
	spec.Rules = append([]admin.Transition(nil), spec.Rules...)
	pay := spec.Rules[0]
	spec.Rules[0] = pay.Require(pay.Reviews...)
	secondStep := &spec.Rules[0].Reviews[1]
	secondStep.Backup, secondStep.BackupMinutes = "backup", 15
	if err := panel.Workflow(spec); err != nil {
		t.Fatal(err)
	}
	const password = "a long test passphrase"
	for _, user := range []string{"seller", "manager", "director", "backup"} {
		if err := panel.Bootstrap(ctx, user, password); err != nil {
			t.Fatal(err)
		}
	}
	changed := plain
	if err := changed.Workflow(admin.Workflow{Field: "status", Initial: "pending", Rules: []admin.Transition{{From: "pending", To: "paid"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := changed.Handler(); err == nil {
		t.Fatal("changed rules admitted")
	}
	if _, err := plain.Handler(); err == nil {
		t.Fatal("lost workflow binding")
	}
	h, err := panel.Handler()
	if err != nil {
		t.Fatal(err)
	}
	var cookie, version string
	serve := func(method, path, body string) *web.Response {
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

	login := func(user string) string {
		cookie = ""
		request("POST", "/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, user, password), 204)
		request("GET", "/workflow", "", 403)
		w := request("POST", "/auth/mfa/start", `{"password":"a long test passphrase"}`, 200)
		var setup map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &setup); err != nil {
			t.Fatal(err)
		}
		secret, err := base32.StdEncoding.DecodeString(setup["secret"])
		if err != nil {
			t.Fatal(err)
		}
		// RFC 6238 client. Use adjacent accepted time steps to avoid waiting
		// for the next code or submitting the enrollment code twice.
		code := func(step int64) string {
			mac := hmac.New(sha1.New, secret)
			mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
			digest := mac.Sum(nil)
			n := binary.BigEndian.Uint32(digest[digest[len(digest)-1]&15:]) & 0x7fffffff
			return fmt.Sprintf("%06d", n%1000000)
		}
		step := time.Now().Unix() / 30
		request("POST", "/auth/mfa/confirm", fmt.Sprintf(`{"ticket":%q,"code":%q}`, setup["ticket"], code(step)), 200)
		request("GET", "/records", "", 401)
		request("POST", "/auth/login", fmt.Sprintf(`{"username":%q,"password":%q,"code":%q}`, user, password, code(step+1)), 204)
		return cookie
	}
	backup := login("backup")
	director := login("director")
	manager := login("manager")
	seller := login("seller")
	request("POST", "/team", `{"username":"clerk","role":"editor","password":"a long test passphrase"}`, 204)
	clerk := login("clerk")
	if strings.Contains(request("GET", "/model", "", 200).Body.String(), "director") {
		t.Fatal("assignment directory exposed")
	}
	const enqueue = `{"action":"enqueue","task":"pending_orders","minutes":60,"key":"4a28b623-da6b-44a4-9382-c1031757d8e9"}`
	request("GET", "/jobs", "", 403)
	request("POST", "/jobs", enqueue, 403)
	cookie = seller
	request("POST", "/jobs", strings.Replace(enqueue, "pending_orders", "foreign_task", 1), 400)
	request("POST", "/jobs", strings.Replace(enqueue, "60", "43201", 1), 400)
	request("GET", "/jobs?state=no", "", 400)
	request("POST", "/jobs", strings.Replace(enqueue, "pending_orders", "order_webhook", 1), 400)
	request("POST", "/jobs", enqueue, 204)
	request("POST", "/jobs", enqueue, 409)
	var delayed int64
	if err := db.QueryRow(`SELECT id FROM shanraq.jobs WHERE kind='admin:orders:pending_orders' AND available_at>now()+interval '59 minutes'`).Scan(&delayed); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO shanraq.jobs(kind,payload,available_at,max_attempts) VALUES('unrelated','{"private":true}',now(),2)`); err != nil {
		t.Fatal(err)
	}
	list := request("GET", "/jobs?state=ready", "", 200).Body.String()
	if !strings.Contains(list, "pending_orders") || strings.Contains(list, "unrelated") || strings.Contains(list, "payload") {
		t.Fatal(list)
	}
	retry := fmt.Sprintf(`{"action":"retry","task":"pending_orders","id":"%d","attempt":1}`, delayed)
	request("POST", "/jobs", retry, 409)
	if _, err := db.Exec(`UPDATE shanraq.jobs SET state='failed',attempts=1,max_attempts=1,finished_at=now() WHERE id=$1`, delayed); err != nil {
		t.Fatal(err)
	}
	request("POST", "/jobs", retry, 204)
	request("POST", "/jobs", retry, 409)
	// Simulate a worker dying after claiming a job but before acknowledging it.
	var orphan int64
	if err := db.QueryRow(`INSERT INTO shanraq.jobs(kind,payload,dedup_key,state,attempts,max_attempts,available_at)
        VALUES ('admin:orders:pending_orders','{}','expired-demo','running',1,3,now()-interval '1 minute') RETURNING id`).Scan(&orphan); err != nil {
		t.Fatal(err)
	}
	run, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- panel.RunTasks(run) }()
	for {
		var completed int
		if err := db.QueryRowContext(run, `SELECT count(*) FROM shanraq.jobs WHERE kind='admin:orders:pending_orders' AND state='done' AND (attempts=2 AND id IN ($1,$2) OR dedup_key LIKE 'schedule:%')`, delayed, orphan).Scan(&completed); err != nil {
			t.Fatal(err)
		}
		if completed >= 3 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("worker stopped early: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("worker exit: %v", err)
	}
	var logged int
	if err := db.QueryRow(`SELECT count(*) FROM shanraq_admin.audit WHERE model='orders' AND action IN ('job_enqueue','job_retry')`).Scan(&logged); err != nil || logged != 2 {
		t.Fatalf("job audit %d: %v", logged, err)
	}

	cookie = seller
	const customer = `{"name":"Steppe Books"}`
	cookie = clerk
	request("POST", "/customers", customer, 403)
	cookie = seller
	request("POST", "/customers", `{"name":"  "}`, 400)
	request("POST", "/customers", customer, 201)
	request("POST", "/customers", `{"name":"steppe books"}`, 409)
	var directory []struct {
		ID, Name, Version string
		Records           int
	}
	customers := func(n int) {
		t.Helper()
		if err := json.Unmarshal(request("GET", "/customers?q=steppe", "", 200).Body.Bytes(), &directory); err != nil || len(directory) != 1 || directory[0].ID != "1" || directory[0].Records != n {
			t.Fatal("customers", err, directory)
		}
	}
	customers(0)
	version = strconv.Quote(directory[0].Version)
	request("PUT", "/customers/1", `{"name":"Steppe Library"}`, 204)
	request("PUT", "/customers/1", customer, 412)
	version = ""
	const draft = `{"customer_id":1,"reference":"X","status":"pending","placed_at":"2026-10-02T10:00:00Z","usd_cents":2500,"weight_kg":"1.25"}`
	paid := strings.Replace(draft, "pending", "paid", 1)
	request("POST", "/records", paid, 400)
	request("POST", "/import", "["+draft+","+paid+"]", 422)
	if got := request("GET", "/records", "", 200).Body.String(); strings.Contains(got, "pending") {
		t.Fatal("import rollback")
	}
	request("POST", "/records", strings.Replace(draft, "2500", "0", 1), 422)
	request("POST", "/records", strings.Replace(draft, "X", "bad key", 1), 422)
	request("POST", "/records", strings.Replace(draft, "id\":1", "id\":99", 1), 409)
	creates := make(chan int, 2)
	for range 2 {
		go func() { creates <- serve("POST", "/records", draft).Code }()
	}
	if x, y := <-creates, <-creates; !(x == 201 && y == 409 || x == 409 && y == 201) {
		t.Fatal("duplicate create", x, y)
	}
	batch := "[" + strings.Replace(draft, "X", "Z", 1) + "," + draft + "]"
	if !strings.Contains(request("POST", "/import", batch, 422).Body.String(), `"row":2`) {
		t.Fatal("duplicate import")
	}
	customers(1)
	request("GET", "/records?field=customer_id&value=1", "", 200)
	read := func(want, ref string) string {
		t.Helper()
		var rows []map[string]string
		if err := json.Unmarshal(request("GET", "/records", "", 200).Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0]["status"] != strconv.Quote(want) || rows[0]["reference"] != strconv.Quote(ref) {
			t.Fatal("wrong order", err, rows)
		}
		version = strconv.Quote(rows[0]["_version"])
		return rows[0]["id"]
	}
	id := read("pending", "X")
	record, flow := "/records/"+id, "/workflow/"+id
	request("DELETE", record, "", 409)
	request("PUT", record, paid, 409)
	request("PUT", record, strings.Replace(draft, "X", "Y", 1), 409)
	request("PUT", record, strings.Replace(draft, "1.25", "1.50", 1), 200)
	latest := func() string {
		t.Helper()
		var events []struct{ ID string }
		if err := json.Unmarshal(request("GET", flow, "", 200).Body.Bytes(), &events); err != nil || len(events) == 0 {
			t.Fatal("missing events", err)
		}
		return events[0].ID
	}
	restore := fmt.Sprintf(`{"action":"restore","event":%q}`, latest())
	request("POST", flow, restore, 412)
	read("pending", "X")
	request("POST", flow, restore, 204)
	read("pending", "X")
	if !strings.Contains(request("GET", "/records", "", 200).Body.String(), "1.25") {
		t.Fatal("weight not restored")
	}
	request("GET", flow, "", 200)
	request("POST", flow, `{"action":"move","to":"shipped"}`, 409)
	const move = `{"action":"move","to":"paid"}`
	request("POST", flow, move, 204)
	request("POST", flow, move, 409)
	request("PUT", record, draft, 409)
	request("POST", flow, restore, 409)
	ticket := latest()
	approve := fmt.Sprintf(`{"action":"approve","event":%q}`, ticket)
	request("POST", flow, approve, 403)
	cookie = clerk
	request("POST", flow, approve, 403)
	request("GET", "/snapshot/"+ticket, "", 403)
	if strings.Contains(request("GET", "/workflow", "", 200).Body.String(), "seller") {
		t.Fatal("another writer's request visible")
	}
	cookie = manager
	request("GET", "/snapshot/"+ticket, "", 200)
	if _, err := db.Exec("UPDATE orders SET usd_cents=3000 WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	request("POST", flow, approve, 412)
	request("POST", flow, fmt.Sprintf(`{"action":"reject","event":%q}`, ticket), 204)
	request("POST", "/notices/"+ticket, "{}", 404)
	if got := request("GET", "/notices", "", 200).Body.String(); strings.Contains(got, "rejected") {
		t.Fatal("reviewer received private notice")
	}
	// Rebuild the handler against the same durable database and key.
	h, err = panel.Handler()
	if err != nil {
		t.Fatal(err)
	}
	cookie = seller
	if !strings.Contains(request("GET", "/notices", "", 200).Body.String(), "rejected") {
		t.Fatal("lost decision")
	}
	for range 2 {
		request("POST", "/notices/"+ticket, "{}", 204)
	}
	if strings.Contains(request("GET", "/notices", "", 200).Body.String(), "rejected") {
		t.Fatal("notice not read")
	}
	cookie = clerk
	read("pending", "X")
	request("POST", flow, move, 204)
	cookie = manager
	request("GET", "/workflow", "", 200)
	accept := fmt.Sprintf(`{"action":"approve","event":%q}`, latest())
	if _, err := db.Exec("ALTER TABLE shanraq_admin.audit ADD CONSTRAINT stop_approval CHECK (action <> 'approve')"); err != nil {
		t.Fatal(err)
	}
	request("POST", flow, accept, 500)
	cookie = clerk
	if strings.Contains(request("GET", "/notices", "", 200).Body.String(), "applied") {
		t.Fatal("uncommitted notice")
	}
	cookie = manager
	read("pending", "X")
	if _, err := db.Exec("ALTER TABLE shanraq_admin.audit DROP CONSTRAINT stop_approval"); err != nil {
		t.Fatal(err)
	}
	// Two submissions race on one pending request. One decision wins.
	codes := make(chan int, 2)
	for range 2 {
		go func() { codes <- serve("POST", flow, accept).Code }()
	}
	a, b := <-codes, <-codes
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatal("concurrent approval", a, b)
	}
	request("POST", flow, accept, 409)
	read("paid", "X")
	request("POST", flow, restore, 409)
	request("PUT", record, draft, 409)
	cookie = clerk
	if strings.Count(request("GET", "/notices", "", 200).Body.String(), "applied") != 1 {
		t.Fatal("expected one approval notice")
	}
	if !strings.Contains(request("GET", "/workflow", "", 200).Body.String(), "manager") {
		t.Fatal("missing decision")
	}
	request("POST", flow, `{"action":"move","to":"shipped"}`, 204)
	read("shipped", "X")

	// Another company can use the same username and reference, but never
	// the first company's session, directory, approval requests or notices.
	other, err := sql.Open("pgx", "dbname=other_desk sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	second := newPanel(other)
	if err := second.Workspace("beta", nil); err != nil {
		t.Fatal(err)
	}
	if err := second.Tasks(tasks...); err != nil {
		t.Fatal(err)
	}
	if err := second.Workflow(spec); err != nil {
		t.Fatal(err)
	}
	if err := second.Bootstrap(ctx, "seller", password); err != nil {
		t.Fatal(err)
	}
	mismatch := *second
	if err := mismatch.Workspace("alpha", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := mismatch.ServeWorkspace(ctx); err == nil {
		t.Fatal("admitted wrong database")
	}
	h, err = second.ServeWorkspace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cookie = seller
	version = ""
	request("GET", "/customers", "", 401)
	login("seller")
	for _, path := range []string{"/customers", "/records", "/workflow", "/notices"} {
		if got := request("GET", path, "", 200).Body.String(); strings.TrimSpace(got) != "[]" {
			t.Fatal("tenant leak", path, got)
		}
	}
	request("POST", "/customers", customer, 201)
	request("POST", "/records", draft, 201)
	read("pending", "X")
	h, err = panel.Handler()
	if err != nil {
		t.Fatal(err)
	}
	cookie = seller
	read("shipped", "X")
	// Exactly one delivery per committed change, even after a failed audit and a repeated decision.
	checkHooks := func(want int) {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM shanraq.jobs WHERE kind='admin:orders:order_webhook' AND NOT (payload::jsonb ? 'snapshot')`).Scan(&n); err != nil || n != want {
			t.Fatal("order notifications", n, err)
		}
	}
	checkHooks(2)
	var largeID string
	if err := db.QueryRow(`INSERT INTO orders(reference,status,placed_at,usd_cents,customer_id) VALUES('BIG','pending',now(),10000,1) RETURNING id::text,'"'||xmin::text||'"'`).Scan(&largeID, &version); err != nil {
		t.Fatal(err)
	}
	flow = "/workflow/" + largeID
	request("POST", flow, move, 204)
	event := latest()
	decision := fmt.Sprintf(`{"action":"approve","event":%q}`, event)
	cookie = director
	request("POST", flow, decision, 403)
	cookie = manager
	request("POST", flow, decision, 204)
	checkHooks(2)
	if !strings.Contains(request("GET", flow, "", 200).Body.String(), `"assigned":"director"`) {
		t.Fatal("missing escalation level")
	}
	cookie = backup
	request("POST", flow, decision, 403)
	cookie = manager
	if _, err := db.Exec(`UPDATE shanraq_admin.reviews SET due_at=now()-interval '1 minute' WHERE event_id=$1 AND level=2`, event); err != nil {
		t.Fatal(err)
	}
	request("POST", flow, decision, 403)
	cookie = seller
	request("POST", flow, decision, 403)
	cookie = director
	request("POST", flow, decision, 403)
	cookie = backup
	if got := request("GET", "/workflow", "", 200).Body.String(); !strings.Contains(got, `"active":"backup"`) || !strings.Contains(got, `"backupUntil"`) {
		t.Fatal("missing handoff", got)
	}
	if !strings.Contains(request("GET", flow, "", 200).Body.String(), `"escalated":true`) {
		t.Fatal("deadline")
	}
	request("POST", flow, decision, 204)
	request("POST", flow, decision, 409)
	checkHooks(3)
}
