package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"shanraq.com/jethttp"
)

func getBook(ctx context.Context, in jethttp.Input) jethttp.Reply {
	if string(in.Param) != "42" {
		return jethttp.JSON(404, "missing book")
	}
	return jethttp.JSON(200, &struct {
		Title string `json:"title"`
	}{"A short history of Go"})
}

func main() {
	books := jethttp.Resource{Get: getBook}
	cfg := jethttp.Config{
		Host:           "example.test",
		AllowAnonymous: true,
		MaxInFlight:    64,
	}
	srv, err := jethttp.New(cfg, books.Routes("/books"))
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:18082")
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		log.Fatal(err)
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(drain); err != nil {
			log.Print(err)
		}
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			log.Print(err)
		}
	}
}
