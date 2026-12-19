package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

func TestCatalogContract(t *testing.T) {
	const first = `{"id":"1","name":"Morning Assam","cents":1200}`
	const second = `{"id":"2","name":"Jasmine Mist","cents":1450}`
	const third = `{"id":"3","name":"Amber Rooibos","cents":1050}`
	for _, name := range []string{"shanraq", "gin", "laravel", "fiber"} {
		t.Run(name, func(t *testing.T) {
			var url string
			if name == "fiber" {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				server := fiberRoutes()
				go func() { _ = server.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
				defer server.ShutdownWithTimeout(3 * time.Second)
				url = "http://" + ln.Addr().String()
			} else {
				handlers := map[string]func() http.Handler{"shanraq": shanraqRoutes, "gin": ginRoutes, "laravel": laravelRoutes}
				server := httptest.NewServer(handlers[name]())
				defer server.Close()
				url = server.URL
			}
			client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
			defer client.CloseIdleConnections()
			for _, tc := range []struct {
				path   string
				status int
				body   string
			}{
				{"/products", 200, "[" + first + "," + second + "," + third + "]"},
				{"/products/1", 200, first}, {"/products/2", 200, second}, {"/products/3", 200, third},
				{"/products/99", 404, `{"error":"not_found"}`},
			} {
				r, err := client.Get(url + tc.path)
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(r.Body)
				r.Body.Close()
				if err != nil || r.StatusCode != tc.status || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || string(data) != tc.body {
					t.Errorf("%s: %d %s %q %v", tc.path, r.StatusCode, r.Header.Get("Content-Type"), data, err)
				}
			}
		})
	}
}
