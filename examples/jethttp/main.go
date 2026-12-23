package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	shnrq "shanraq.com"
)

func getBook(ctx context.Context, in shnrq.Input) shnrq.Reply {
	if string(in.Param) != "42" {
		return shnrq.JSON(404, "missing book")
	}
	return shnrq.JSON(200, &struct {
		Title string `json:"title"`
	}{"A short history of Go"})
}

func main() {
	books := shnrq.Resource{Get: getBook}
	cfg := shnrq.Config{
		Host:           "example.test",
		AllowAnonymous: true,
		MaxInFlight:    64,
	}
	srv, err := shnrq.New(cfg, books.Routes("/books"))
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:18082")
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Run(ctx, ln, 10*time.Second); err != nil {
		log.Fatal(err)
	}
}
