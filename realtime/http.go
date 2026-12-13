package realtime

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SSE streams one envelope per message. Last-Event-ID takes priority over
// the after parameter on a browser's native EventSource reconnect.
func (c *Channel) SSE() http.Handler {
	return c.handler(false, nil)
}

// Receive handles a complete UTF-8 text message on the subscribed channel.
// Check command permissions and validate the payload before publishing.
// Returning an error closes the connection with a policy violation.
type Receive func(*http.Request, []byte) error

// WebSocket accepts HTTP/1.1 upgrades. A nil receive callback is read-only.
func (c *Channel) WebSocket(receive Receive) http.Handler {
	return c.handler(true, receive)
}

func sameOrigin(r *http.Request, expected string) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	if expected == "" {
		expected = scheme + r.Host
	}
	return len(origins) == 1 && strings.EqualFold(origins[0], expected)
}

func (c *Channel) handler(ws bool, receive Receive) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" {
			w.Header().Set("Allow", "GET")
			http.Error(w, "GET required", 405)
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "unexpected body", 400)
			return
		}
		if !sameOrigin(r, c.hub.opts.Origin) || !c.allow(r) {
			http.Error(w, "forbidden", 403)
			return
		}
		if ws && !handshake(w, r) {
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["after"]) > 1 || len(r.Header.Values("Last-Event-ID")) > 1 {
			http.Error(w, "invalid cursor", 400)
			return
		}
		after := r.Header.Get("Last-Event-ID")
		if after == "" {
			after = q.Get("after")
		}
		if len(after) > 128 {
			http.Error(w, "invalid cursor", 400)
			return
		}
		s, replay, err := c.subscribe(after)
		if err != nil {
			w.Header().Set("Retry-After", "3")
			status := 503
			if err == ErrFull {
				status = 429
			}
			http.Error(w, http.StatusText(status), status)
			return
		}
		defer c.release(s)
		if ws {
			c.socket(w, r, s, replay, receive)
		} else {
			c.stream(w, r, s, replay)
		}
	})
}

// A slow replay can span several authorization intervals.
func (c *Channel) replay(r *http.Request, s *subscriber, events []event, write func(event) error) bool {
	nextCheck := time.Now().Add(c.hub.opts.Heartbeat)
	for _, e := range events {
		select {
		case <-s.done:
			return false
		case <-r.Context().Done():
			return false
		default:
		}
		if !time.Now().Before(nextCheck) {
			if !c.allow(r) {
				return false
			}
			nextCheck = time.Now().Add(c.hub.opts.Heartbeat)
		}
		if write(e) != nil {
			return false
		}
	}
	return true
}

func (c *Channel) stream(w http.ResponseWriter, r *http.Request, s *subscriber, replay []event) {
	ctl := http.NewResponseController(w)
	if err := ctl.SetWriteDeadline(time.Time{}); err != nil {
		http.Error(w, "streaming unavailable", http.StatusNotImplemented)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	var buf bytes.Buffer
	write := func(e event) error {
		if err := ctl.SetWriteDeadline(time.Now().Add(c.hub.opts.WriteTimeout)); err != nil {
			return err
		}
		buf.Reset()
		if e.id == "" {
			buf.WriteString(": heartbeat\n\n")
		} else {
			buf.WriteString("id: ")
			buf.WriteString(e.id)
			buf.WriteString("\ndata: ")
			buf.Write(e.wire)
			buf.WriteString("\n\n")
		}
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
		if err := ctl.Flush(); err != nil {
			return err
		}
		// Do not leave a deadline running during the idle interval.
		return ctl.SetWriteDeadline(time.Time{})
	}
	if !c.replay(r, s, replay, write) {
		return
	}
	tick := time.NewTicker(c.hub.opts.Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !c.allow(r) || write(event{}) != nil {
				return
			}
		case e := <-s.queue:
			if write(e) != nil {
				return
			}
		}
	}
}
