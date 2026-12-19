// Command review serves the same two read-only catalog endpoints on four routers.
// Run one adapter per process. Keep this synthetic service on an isolated test network.
package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/gofiber/fiber/v3"
)

type product struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Cents int    `json:"cents"`
}

var products = []product{{"1", "Morning Assam", 1200}, {"2", "Jasmine Mist", 1450}, {"3", "Amber Rooibos", 1050}}
var missing = map[string]string{"error": "not_found"}

func lookup(id string) (product, bool) {
	for _, p := range products {
		if p.ID == id {
			return p, true
		}
	}
	return product{}, false
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: review shanraq|gin|fiber|laravel")
	}
	var h http.Handler
	var app *fiber.App
	switch os.Args[1] {
	case "shanraq":
		h = shanraqRoutes()
	case "gin":
		h = ginRoutes()
	case "laravel":
		h = laravelRoutes()
	case "fiber":
		app = fiberRoutes()
	default:
		log.Fatal("unknown adapter")
	}
	addr := os.Getenv("REVIEW_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8092"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("serving %s on %s", os.Args[1], ln.Addr())
	if app != nil {
		log.Fatal(app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}))
	}
	server := http.Server{Handler: h, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(server.Serve(ln))
}
