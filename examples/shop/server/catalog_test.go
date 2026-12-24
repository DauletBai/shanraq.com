package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func checkCatalog(t *testing.T, db *sql.DB, manager client, id string) {
	t.Helper()
	guest := client{handler: manager.handler}
	const endpoint = "/api/admin/catalog"
	guest.want(t, endpoint, "{}", 401)
	var version int64
	if err := db.QueryRow("SELECT version FROM shanraq.tea_products WHERE id=$1", id).Scan(&version); err != nil {
		t.Fatal(err)
	}
	const photo = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	payload := fmt.Sprintf(`{"id":%s,"version":%d,"category":"Tea","listing":{"subcategory":"Herbal","title":"Tea & honey","description":"</script><b>","attributes":[{"name":"Leaf","value":"Fine"}],"slug":"tea-honey"},"photos":["%s",null,null],"remove":[false,false,false]}`, id, version, photo)
	for _, bad := range []string{strings.Replace(payload, "tea-honey", "../bad", 1), strings.Replace(payload, photo, "YWJj", 1), strings.Replace(payload, `"Fine"}`, `"Fine"},{"name":"leaf","value":"More"}`, 1)} {
		manager.want(t, endpoint, bad, 422)
	}
	manager.want(t, endpoint, payload, 200)
	manager.want(t, endpoint, payload, 409)
	path := "/products/" + id
	for _, suffix := range []string{"", "-previous-name"} {
		w := guest.call(t.Context(), path+suffix, "")
		if w.Code != 301 || w.Header().Get("Location") != path+"-tea-honey" {
			t.Fatal("redirect", w.Code, w.Header().Get("Location"))
		}
	}
	page := guest.want(t, path+"-tea-honey", "", 200)
	_, rest, ok := strings.Cut(page, `<script type="application/ld+json">`)
	data, _, _ := strings.Cut(rest, "</script>")
	if !ok || !json.Valid([]byte(data)) || strings.Contains(page, "</script><b>") || !strings.Contains(page, "<title>Tea &amp; honey</title>") || !strings.Contains(page, `rel="canonical"`) || !strings.Contains(data, `"price":"15.00"`) {
		t.Fatal("bad metadata", data)
	}
	image := "/api/photo?id=" + id + "&slot="
	guest.want(t, image+"1", "", 200)
	guest.want(t, image+"2", "", 404)
	guest.want(t, image+"4", "", 404)
	if _, err := db.Exec("UPDATE shanraq.tea_products SET archived=true WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	guest.want(t, path+"-tea-honey", "", 404)
	guest.want(t, image+"1", "", 404)
}
