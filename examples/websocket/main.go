// A local Studio feed with synthetic, public deployment snapshots.
// A TLS proxy on localhost:8443 forwards /ws to 127.0.0.1:8091.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"shanraq.com/jethttp/ws"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	const channel = "public/demo"
	s, err := ws.New(ws.Config{
		Host: "localhost:8443", Origin: "https://localhost:8443", Path: "/ws",
		// This channel contains no private data. For a private channel, look
		// up the current session and return "" unless it still has access.
		Authorize: func(*ws.Request) string { return channel },
	})
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:8091")
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	log.Printf("Local snapshot feed listening on %s", ln.Addr())
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	phases := []string{"queued", "building", "testing", "deploying", "ready"}
	var seq uint64
	for {
		select {
		case <-ctx.Done():
			deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Shutdown(deadline); err != nil {
				log.Print(err)
			}
			return
		case err := <-done:
			if !errors.Is(err, net.ErrClosed) {
				log.Print(err)
			}
			return
		case <-tick.C:
			seq++
			snapshot, err := json.Marshal(struct {
				Sequence uint64 `json:"sequence"`
				Stage    string `json:"stage"`
			}{seq, phases[(seq-1)%uint64(len(phases))]})
			if err != nil {
				log.Print(err)
				return
			}
			if _, err = s.Publish(channel, snapshot); err != nil {
				log.Print(err)
				return
			}
		}
	}
}
