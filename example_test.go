package shanraq_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"shanraq.com"
)

// Add one typed endpoint to an existing standard library router.
func ExampleJSON() {
	type item struct {
		ID string `json:"id"`
	}
	mux := http.NewServeMux()
	mux.Handle("GET /items/{id}", shanraq.JSON(http.StatusOK, func(r *http.Request) (item, error) {
		return item{ID: r.PathValue("id")}, nil
	}))

	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest("GET", "/items/42", nil))
	fmt.Println(res.Code, strings.TrimSpace(res.Body.String()))
	// Output: 200 {"id":"42"}
}

// Reject unknown fields and limit the JSON request body to 1 KiB.
func ExampleDecode() {
	type order struct {
		Quantity int `json:"quantity"`
	}
	create := shanraq.JSON(http.StatusCreated, func(r *http.Request) (order, error) {
		return shanraq.Decode[order](r, 1024)
	})
	for _, body := range []string{`{"quantity":2}`, `{"quantity":2,"extra":true}`} {
		req := httptest.NewRequest("POST", "/orders", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		create.ServeHTTP(res, req)
		fmt.Println(res.Code)
	}
	// Output:
	// 201
	// 400
}
