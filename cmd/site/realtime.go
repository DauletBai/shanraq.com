package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"slices"

	"shanraq.com"
	"shanraq.com/realtime"
)

type order struct {
	Tea   string `json:"tea"`
	Stage string `json:"stage"`
}

func liveDemo(ctx context.Context, mux *shanraq.Mux) {
	hub := realtime.New(ctx, realtime.Options{MaxConnections: 128, MaxBytes: 512})
	mux.Handle("GET /live/client.js", realtime.Client())
	for _, name := range []string{"almaty", "astana"} {
		ch := hub.Channel(name, realtime.Public)
		base := "/live/" + name
		publish := func(in order) error {
			if !slices.Contains([]string{"Milk tea", "Millet tea", "Mint tea", "Sea buckthorn tea"}, in.Tea) ||
				!slices.Contains([]string{"Order placed", "Brewing", "Ready for pickup"}, in.Stage) {
				return errors.New("invalid order")
			}
			return ch.Publish(in)
		}
		mux.Handle("GET "+base+"/sse", ch.SSE())
		mux.Handle("GET "+base+"/ws", ch.WebSocket(func(r *http.Request, b []byte) error {
			var in order
			if err := json.Unmarshal(b, &in, json.RejectUnknownMembers(true)); err != nil {
				return err
			}
			return publish(in)
		}))
		mux.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) {
			in, err := shanraq.Decode[order](r, 512)
			if err != nil {
				shanraq.WriteError(w, r, err)
				return
			}
			if publish(in) != nil {
				http.Error(w, "invalid order", 400)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
}
