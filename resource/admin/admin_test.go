package admin

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	shnrq "shanraq.com"
	"shanraq.com/jethttp/web"
	"shanraq.com/resource"
)

func TestPreview(t *testing.T) {
	type record struct {
		ID    int64 `json:"id"`
		Price int64 `json:"price"`
	}
	db := resource.NewMemory(func(id int64, v int64) record { return record{id, v} })
	service := resource.NewService(db, func(in shnrq.Input) (int64, shnrq.Reply) { return 9223372036854775807, shnrq.Reply{} }, PreviewPolicy())
	const host = "127.0.0.1:5000"
	h := handler("books", []Field{{Name: "price", Kind: "money"}}, service.Actions(), host, "key-a", "key-b")
	call := func(method, path, key, origin, mime string, want int) string {
		t.Helper()
		u, err := url.Parse("http://" + host + path)
		if err != nil {
			t.Fatal(err)
		}
		r := web.RequestForTest(t.Context(), method, u, nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", mime)
		r.Header.Set("Authorization", "Bearer "+key)
		w := web.NewResponse(r.ID)
		h(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, path := range []string{"/", "/admin.js", "/admin.css", "/mark.svg"} {
		body := call("GET", path, "", "", "", 200)
		if len(body) == 0 || strings.Contains(body, "key-a") {
			t.Fatal(path)
		}
	}
	call("GET", "/model", "bad", "", "", 401)
	call("GET", "/model", "key-b", "http://elsewhere", "", 403)
	if !strings.Contains(call("GET", "/model", "key-b", "http://"+host, "", 200), `"role":"viewer"`) {
		t.Fatal("missing role")
	}
	call("GET", "/records", "", "", "", 401)
	call("POST", "/records", "key-a", "", "text/plain", 415)
	call("POST", "/records", "key-b", "", "application/json", 403)
	call("POST", "/records", "key-a", "", "application/json", 201)
	call("PUT", "/records/1", "key-b", "", "application/json", 403)
	call("DELETE", "/records/1", "key-b", "", "", 403)
	call("GET", "/records/1", "key-b", "", "", 200)
	var rows []map[string]string
	if err := json.Unmarshal([]byte(call("GET", "/records?limit=11", "key-b", "", "", 200)), &rows); err != nil || len(rows) != 1 || rows[0]["price"] != "9223372036854775807" {
		t.Fatal(err, rows)
	}
	call("DELETE", "/records/1", "key-a", "", "", 204)
	call("GET", "/records/1", "key-a", "", "", 404)
}
