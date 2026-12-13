package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/api"
	"shanraq.com/api/apitest"
)

func TestDemoContract(t *testing.T) {
	mux := new(shanraq.Mux)
	service := api.New(mux, "Tea API", "v1")
	h := siteHandler(t.Context(), mux, service, false)
	var spec bytes.Buffer
	if err := service.Export(&spec); err != nil {
		t.Fatal(err)
	}
	contract := apitest.Parse(t, spec.Bytes())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/openapi.json", nil))
	if !bytes.Equal(w.Body.Bytes(), spec.Bytes()) {
		t.Fatal("served contract differs from export")
	}
	const base = "/api/v1/teas"
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"Tea","price_tiyn":0,"available":false}`, 201},
		{`{"name":"A\u0000B","price_tiyn":1,"available":true}`, 422},
		{`{"name":"Tea","price_tiyn":1,"available":null}`, 422},
		{`{"name":"Tea","price_tiyn":1,"available":true,"extra":123}`, 400},
		{`{}`, 422},
	} {
		r := httptest.NewRequest("POST", base, strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		contract.Check(t, "POST", base, c.want, w)
	}
	mux = new(shanraq.Mux)
	prod := siteHandler(t.Context(), mux, api.New(mux, "Tea API", "v1"), true)
	for _, path := range []string{base, "/examples/realtime", "/live/client.js", "/live/almaty/sse", "/live/astana/ws", "/api/docs", "/openapi.json", "/api/docs/ui/explorer.js"} {
		w := httptest.NewRecorder()
		prod.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}
