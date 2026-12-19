package main

import (
	"github.com/gofiber/fiber/v3"
	"time"
)

func fiberRoutes() *fiber.App {
	app := fiber.New(fiber.Config{ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second})
	app.Get("/products", func(c fiber.Ctx) error {
		return c.JSON(products)
	})
	app.Get("/products/:id", func(c fiber.Ctx) error {
		p, ok := lookup(c.Params("id"))
		if !ok {
			return c.Status(404).JSON(missing)
		}
		return c.JSON(p)
	})
	return app
}
