package main

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"log/slog"
	"net/http"
)

func laravelRoutes() http.Handler {
	router := routing.New()
	router.Get("/products", func(*web.Request) *web.Response {
		return web.JSON(products)
	})
	router.Get("/products/{id}", func(r *web.Request) *web.Response {
		p, ok := lookup(r.PathValue("id"))
		if !ok {
			return web.JSON(missing).WithStatus(404)
		}
		return web.JSON(p)
	})
	handler, err := router.Handler()
	if err != nil {
		panic(err)
	}
	cfg := config.Default()
	cfg.App.Env = config.Production
	return &web.Kernel{Config: cfg, Handler: handler, Logger: slog.New(slog.DiscardHandler)}
}
