// This test is copied into a freshly generated products package.
package products

import (
	"bytes"
	"encoding/json/v2"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com/api"
)

func TestGeneratedWireFormat(t *testing.T) {
	encode := Model{}.ShanraqJSONEncoder()
	for _, m := range []Model{
		{},
		{ID: math.MaxInt64, Input: Input{Name: "Қазақ 😀\n\t\x00\\\"<&>\u2028", PriceTiyn: math.MinInt64, Active: true}},
		{ID: -1, Input: Input{Name: strings.Repeat("x", 128<<10), PriceTiyn: math.MaxInt64}},
	} {
		want, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		got, err := encode([]byte("prefix"), m)
		if err != nil || !bytes.Equal(got, append([]byte("prefix"), want...)) {
			t.Fatalf("wire mismatch: %.120s, %v", got, err)
		}
	}
	if _, err := encode(nil, Model{Input: Input{Name: "\xff"}}); err == nil {
		t.Fatal("accepted invalid UTF-8")
	}
}

func TestCollectionResponses(t *testing.T) {
	h := http.NewServeMux()
	store := NewMemory()
	Mount(h, api.New(h, "Test", "v1"), store)
	get := func(path string, status int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: %d %.100s", path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	for _, path := range []string{"/api/products", "/api/v1/products"} {
		expected := "[]"
		if strings.Contains(path, "v1") {
			expected = `{"items":[],"next_cursor":""}`
		}
		if got := string(get(path, 200)); got != expected {
			t.Fatal(got)
		}
	}
	for _, name := range []string{"quoted \"first\"", "second"} {
		if _, err := store.Create(t.Context(), Input{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	var page api.Page[Model]
	data := get("/api/v1/products?limit=1", 200)
	if err := json.Unmarshal(data, &page); err != nil || len(page.Items) != 1 || page.Items[0].ID != 1 || page.Next == "" {
		t.Fatalf("cursor response: %s, %v", data, err)
	}
	if _, err := store.Create(t.Context(), Input{Name: "\xff"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/products", "/api/v1/products", "/api/products/3", "/api/v1/products/3"} {
		body := get(path, 500)
		var problem map[string]any
		if err := json.Unmarshal(body, &problem); err != nil || !bytes.Contains(body, []byte("internal_error")) || bytes.Contains(body, []byte("first")) {
			t.Fatalf("partial response %s: %s", path, body)
		}
	}
}
