package resource_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"shanraq.com"
	"shanraq.com/kz"
	"shanraq.com/resource"
	"shanraq.com/validation"
)

type input struct {
	Name string `json:"name"`
}
type record struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func build(id int64, in input) record { return record{id, in.Name} }

func TestCRUD(t *testing.T) {
	mux := http.NewServeMux()
	resource.Register(mux, "/items", resource.NewMemory(build), func(in input) map[string]string {
		if in.Name == "" {
			return map[string]string{"name": "required"}
		}
		return nil
	})
	for _, tc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "/items", "", 200, `[]`},
		{"POST", "/items", "", 415, "expected_json"},
		{"POST", "/items", `{"id":1,"name":"x"}`, 400, "invalid_json"},
		{"POST", "/items", `{}`, 422, `"name":"required"`},
		{"POST", "/items", `{"name":"A"}`, 201, `"id":1`},
		{"POST", "/items", `{"name":"B"}`, 201, `"id":2`},
		{"GET", "/items?after=1&limit=1", "", 200, `[{"id":2,"name":"B"}]`},
		{"GET", "/items?after=-1", "", 400, "invalid_after"},
		{"GET", "/items?limit=101", "", 400, "invalid_limit"},
		{"GET", "/items/0", "", 400, "invalid_id"},
		{"GET", "/items/1", "", 200, `"name":"A"`},
		{"PUT", "/items/1", `{}`, 422, "validation_failed"},
		{"PUT", "/items/1", `{"name":"C"}`, 200, `"name":"C"`},
		{"GET", "/items/1", "", 200, `"name":"C"`},
		{"PATCH", "/items/1", "", 405, ""},
		{"DELETE", "/items/1", "", 204, ""},
		{"GET", "/items/1", "", 404, "not_found"},
		{"PUT", "/items/1", `{"name":"D"}`, 404, "not_found"},
		{"DELETE", "/items/1", "", 404, "not_found"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || (tc.status == 204 && w.Body.Len() != 0) {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
}

func TestConcurrentMemory(t *testing.T) {
	m := resource.NewMemory(build)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if _, err := m.Create(ctx, input{"A"}); err != nil {
				t.Error(err)
			}
			if _, err := m.List(ctx, 0, 10); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	rows, err := m.List(ctx, 0, 100)
	if err != nil || len(rows) != 100 {
		t.Fatalf("%d %v", len(rows), err)
	}
	for i, row := range rows {
		if row.ID != int64(i+1) {
			t.Errorf("row %d: %v", i, row)
		}
	}
	cancel()
	if err := m.Delete(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, err := m.Get(t.Context(), 1); err != nil {
		t.Error(err)
	}
}

func TestValidationMessages(t *testing.T) {
	mux := http.NewServeMux()
	store := resource.NewMemory(build)
	resource.Register(mux, "/items", store, func(in input) map[string]string {
		fields := map[string]string{}
		validation.Check(fields, "name", in.Name, validation.Required, validation.MinLength(2))
		return fields
	})
	localized := shanraq.Chain(mux, shanraq.WithValidationMessages(kz.ValidationMessages))
	for _, tc := range []struct {
		handler                             http.Handler
		method, path, accept, lang, message string
	}{
		{mux, "POST", "/items", "ru", "", ""},
		{localized, "POST", "/items", "en-US", "en", "This field is required."},
		{localized, "PUT", "/items/1", "en;q=0.5, ru-RU", "ru", "Заполните это поле."},
		{localized, "POST", "/items?lang=kk", "ru", "kk", "Бұл өрісті толтырыңыз."},
		{localized, "POST", "/items", "", "kk", "Бұл өрісті толтырыңыз."},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"name":" "}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept-Language", tc.accept)
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, r)
		var data struct {
			Code     string            `json:"error"`
			Fields   map[string]string `json:"fields"`
			Messages map[string]string `json:"messages"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if w.Code != 422 || data.Code != "validation_failed" || data.Fields["name"] != "required" ||
			data.Messages["name"] != tc.message || w.Header().Get("Content-Language") != tc.lang {
			t.Fatalf("language %q: %d %v %s", tc.lang, w.Code, w.Header(), w.Body)
		}
		if tc.lang == "" && (data.Messages != nil || w.Header().Get("Vary") != "") {
			t.Fatal("unexpected localization without middleware")
		}
		if tc.lang != "" && w.Header().Get("Vary") != "Accept-Language" {
			t.Fatal("missing language variation")
		}
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"name":1}`, 400}, {`{"name":"Шай"}`, 201},
	} {
		r := httptest.NewRequest("POST", "/items", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		localized.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Content-Language") != "" || strings.Contains(w.Body.String(), "messages") {
			t.Fatalf("unexpected response: %d %v %s", w.Code, w.Header(), w.Body)
		}
	}
	rows, err := store.List(t.Context(), 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Name != "Шай" {
		t.Fatalf("unexpected records: %v %v", rows, err)
	}
}
