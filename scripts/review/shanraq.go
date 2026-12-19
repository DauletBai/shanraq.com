package main

import (
	"net/http"
	shnrq "shanraq.com"
)

func shanraqRoutes() http.Handler {
	mux := new(shnrq.Mux)
	mux.HandleFunc("GET /products", shnrq.JSON(200, func(*http.Request) ([]product, error) {
		return products, nil
	}))
	mux.HandleFunc("GET /products/{id}", shnrq.JSON(200, func(r *http.Request) (product, error) {
		p, ok := lookup(r.PathValue("id"))
		if !ok {
			return product{}, &shnrq.Problem{Status: 404, Code: "not_found"}
		}
		return p, nil
	}))
	return mux
}
