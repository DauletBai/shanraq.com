package readhttp

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"testing"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
	"shanraq.com/observe"
	"shanraq.com/security"
)

func TestDeferredPolicyHeaders(t *testing.T) {
	monitor := observe.New(observe.Options{})
	scopes := newRequestScopes(t.Context())
	w := new(response)
	var held []string
	var lastID string
	for _, mode := range []string{"direct", "before", "after", "plain", "direct"} {
		w.reset()
		if w.policy != (webpolicy.BufferedHeaders{}) || len(w.header) != 0 {
			t.Fatal("previous response is still visible")
		}
		req, err := http.NewRequest("GET", "http://example.test/data", nil)
		if err != nil {
			t.Fatal(err)
		}
		var id string
		h := monitor.HTTP(security.Protect(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			id = observe.RequestID(r.Context())
			if id == "" || id == lastID || len(w.header) != 0 || w.policy.RequestID != id {
				t.Fatal("expected a fresh ID without a response map")
			}
			if mode == "plain" {
				_, _ = io.WriteString(out, "ok")
				return
			}
			if mode == "before" {
				h := out.Header()
				if h.Get("X-Request-Id") != id || webpolicy.DefaultBlock(h, 1) == "" {
					t.Fatal("missing policy before write")
				}
				held = h["X-Request-Id"]
				h.Del("X-Frame-Options")
				h.Set("X-Example", "custom")
			}
			respond.Write(out, 200, "application/json", []byte("{}"))
			if mode == "after" {
				h := out.Header()
				if h.Get("X-Request-Id") != id || h.Get("Content-Type") != "application/json" {
					t.Fatal("missing fields after commit")
				}
				h.Set("X-Example", "late")
				h["X-Request-Id"][0] = "changed"
				if held[0] != lastID || observe.RequestID(r.Context()) != id {
					t.Fatal("mutating a header changed earlier storage or context")
				}
			}
		})))
		scopes.serve(h, w, req)
		if mode == "direct" && len(w.header) != 0 {
			t.Fatal("buffered response populated the map")
		}
		if lastID == "" && w.header != nil {
			t.Fatal("buffered response allocated a header map")
		}
		var wire bytes.Buffer
		if !w.send(&wire, false) {
			t.Fatal("response failed")
		}
		res, err := http.ReadResponse(bufio.NewReader(&wire), req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		want := make(http.Header)
		webpolicy.Apply(want)
		want.Set("X-Request-Id", id)
		want.Set("Content-Type", "application/json")
		want.Set("Content-Length", "2")
		wantBody := "{}"
		if mode == "plain" {
			want.Set("Content-Type", "text/plain; charset=utf-8")
			wantBody = "ok"
		}
		if mode == "before" {
			want.Del("X-Frame-Options")
			want.Set("X-Example", "custom")
		}
		res.Header.Del("Date")
		if err != nil || string(body) != wantBody || !reflect.DeepEqual(res.Header, want) {
			t.Fatalf("%s: got %v, %q, %v, want %v", mode, res.Header, body, err, want)
		}
		lastID = id
	}
	if n := monitor.Snapshot().Bytes; n != 10 {
		t.Fatalf("recorded %d bytes, want 10", n)
	}
}

func TestPolicyHeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(http.Header)
		fast   bool
	}{
		{"JSON", func(http.Header) {}, true},
		{"HTML", func(h http.Header) { h.Set("Content-Type", "text/html; charset=utf-8") }, true},
		{"extra", func(h http.Header) { h.Add("Set-Cookie", "a=b") }, false},
		{"policy", func(h http.Header) { h.Set("Content-Security-Policy", "default-src 'none'") }, false},
		{"missing", func(h http.Header) { h.Del("X-Frame-Options"); h.Set("X-Test", "ok") }, false},
		{"duplicate", func(h http.Header) { h.Add("Referrer-Policy", "origin") }, false},
		{"newline", func(h http.Header) { h.Set("X-Request-Id", "ID\r\nX-Test: invalid") }, false},
		{"multiple", func(h http.Header) { h.Add("X-Request-Id", "OTHER") }, false},
		{"media", func(h http.Header) { h.Set("Content-Type", "text/plain") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := response{header: make(http.Header)}
			webpolicy.Apply(w.header)
			w.header.Set("Content-Type", "application/json")
			w.header.Set("X-Request-Id", "ABC123")
			tc.change(w.header)
			if w.writePolicyHeaders() != tc.fast {
				t.Fatal("unexpected serialization path")
			}
			w.wire.Reset()
			var standard bytes.Buffer
			standard.WriteString("HTTP/1.1 200 OK\r\n")
			w.header.Write(&standard)
			w.WriteHeader(200)
			parse := func(b *bytes.Buffer) http.Header {
				b.WriteString("\r\n")
				r, err := http.ReadResponse(bufio.NewReader(b), nil)
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				r.Header.Del("Date")
				return r.Header
			}
			if got, want := parse(&w.wire), parse(&standard); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

type interruptedConn struct {
	net.Conn
	writes int
}

func (c *interruptedConn) Write(p []byte) (int, error) {
	c.writes++
	if c.writes == 1 {
		return len(p), nil
	}
	return len(p) / 2, io.ErrUnexpectedEOF
}

func TestInterruptedTransfer(t *testing.T) {
	w := response{header: make(http.Header)}
	if _, err := w.Write(make([]byte, bodyLimit)); err != nil {
		t.Fatal(err)
	}
	c := new(interruptedConn)
	if w.send(c, false) || c.writes != 2 {
		t.Fatal("expected connection close after partial body write")
	}
	if w.body != nil || w.wire.Cap() > retainedLimit {
		t.Fatal("large buffer retained after partial write")
	}
	for _, p := range w.parts[:cap(w.parts)] {
		if p != nil {
			t.Fatal("write descriptor retained response storage")
		}
	}
}

func TestStatusPrefixIsolation(t *testing.T) {
	w := response{header: make(http.Header)}
	const fixed = "Tue, 15 Dec 2026 00:00:00 GMT"
	for _, tc := range []struct {
		status int
		date   string
	}{
		{200, "auto"}, {201, "auto"}, {200, fixed}, {404, fixed},
		{200, ""}, {204, ""}, {404, "auto"}, {200, "auto"},
	} {
		w.reset()
		if tc.date == "" {
			w.header["Date"] = nil
		} else if tc.date != "auto" {
			w.header.Set("Date", tc.date)
		}
		// Simulate a stale cached prefix without waiting for a wall clock tick.
		if tc.status == 404 && tc.date == "auto" {
			w.second = -1
			w.okPrefix = []byte("stale")
		}
		w.WriteHeader(tc.status)
		w.header.Set("Date", "late")
		c := new(bufferConn)
		if !w.send(c, false) {
			t.Fatal("send failed")
		}
		r, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != tc.status || r.Status != strconv.Itoa(tc.status)+" "+http.StatusText(tc.status) {
			t.Fatal(r.Status)
		}
		dates := r.Header.Values("Date")
		switch tc.date {
		case "auto":
			if _, err := http.ParseTime(r.Header.Get("Date")); err != nil || len(dates) != 1 {
				t.Fatalf("invalid date %q", dates)
			}
		case "":
			if len(dates) != 0 {
				t.Fatal(dates)
			}
		default:
			if len(dates) != 1 || dates[0] != fixed {
				t.Fatal(dates)
			}
		}
	}
}

func TestTypedResponseDelivery(t *testing.T) {
	var w response
	for _, tc := range []struct {
		size                   int
		extra                  string
		head, close, monitored bool
	}{
		{11, "", false, false, true},
		{smallLimit, "", false, false, false},
		{smallLimit + 1, "", false, false, true},
		{localBodyLimit, "", false, true, false},
		{9999, "-tail", false, false, true},
		{10000, "", false, false, false},
		{vectorThreshold - 1, "", false, true, true},
		{vectorThreshold, "", false, false, false},
		{5, "-tail", false, false, true},
		{0, "later", false, false, false},
		{7, "", false, true, true},
		{128, "", true, false, true},
		{9, "", false, false, false},
	} {
		w.reset()
		w.head = tc.head
		src := bytes.Repeat([]byte("x"), tc.size)
		want := string(src) + tc.extra
		if tc.monitored {
			w.policy = webpolicy.BufferedHeaders{RequestID: "ABC", Media: "application/json"}
			w.WriteHeader(200)
			if _, err := w.Write(src); err != nil {
				t.Fatal(err)
			}
		} else if !w.WriteBuffered(200, "application/json", src) {
			t.Fatal("rejected buffered response")
		}
		clear(src)
		if (w.framed != 0) != (tc.size > 0 && tc.size < vectorThreshold && !tc.head) {
			t.Fatalf("wrong framing for %+v", tc)
		}
		if tc.extra != "" {
			if _, err := w.WriteString(tc.extra); err != nil {
				t.Fatal(err)
			}
		}
		var conn pipelineConn
		if w.send(&conn, tc.close) == tc.close || conn.writes != 1 {
			t.Fatalf("wrong keep-alive or write count for %+v", tc)
		}
		method := "GET"
		if tc.head {
			method = "HEAD"
		}
		reader := bufio.NewReader(&conn.dst)
		resp, err := http.ReadResponse(reader, &http.Request{Method: method})
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.ContentLength != int64(len(want)) || resp.Close != tc.close ||
			(resp.Header.Get("X-Request-Id") != "") != tc.monitored || reader.Buffered()+conn.dst.Len() != 0 {
			t.Fatalf("invalid response for %+v: %v, %v", tc, resp, err)
		}
		if tc.head {
			want = ""
		}
		if string(got) != want {
			t.Fatalf("body changed for %+v", tc)
		}
	}
	w.reset()
	w.WriteBuffered(200, "application/json", []byte("{}"))
	if w.send(&interruptedConn{writes: 1}, false) {
		t.Fatal("kept connection after short write")
	}
}

func TestTypedDeliverySwitchesStorage(t *testing.T) {
	var cache bodyCache
	w := response{cache: &cache}
	src := bytes.Repeat([]byte("a"), 16<<10)
	for i, peers := range []int{17, 16, 16} {
		if !w.WriteBuffered(200, "application/json", src) {
			t.Fatal("rejected typed response")
		}
		if i == 1 {
			if w.framed != 0 || w.prefix == nil {
				t.Fatal("shared body was not prefixed")
			}
		} else if w.framed == 0 || cap(w.body) != 0 {
			t.Fatal("local response used a second buffer")
		}
		// Cross the sharing threshold in both directions before send.
		cache.setConnections(peers)
		var conn pipelineConn
		if !w.send(&conn, false) || conn.writes != 1 || !bytes.HasSuffix(conn.dst.Bytes(), src) {
			t.Fatal("failed single write after policy change")
		}
		w.reset()
		if i < 2 && (w.wire.Cap() > localBodyLimit || w.body != nil || w.prefix != nil || cache.count != i) {
			t.Fatal("retained shared storage or lost a cache entry")
		}
	}
}

func TestColdPolicyFrameReservation(t *testing.T) {
	for _, media := range []string{"application/json", "text/html; charset=utf-8"} {
		for _, n := range []int{11, 232, 513, smallLimit, localBodyLimit} {
			data := bytes.Repeat([]byte("x"), n)
			w := &response{}
			h := observe.New(observe.Options{}).HTTP(security.Protect(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
				respond.Write(out, 200, media, data)
			})))
			scopes := newRequestScopes(t.Context())
			req, err := http.NewRequest("GET", "http://example.test/test", nil)
			if err != nil {
				t.Fatal(err)
			}
			scopes.serve(h, w, req)
			if w.policy.BodySize != n || w.framed == 0 || w.length != n {
				t.Fatalf("%s, %d bytes: missing size hint or inline frame", media, n)
			}
			var wire bytes.Buffer
			if !w.send(&wire, false) {
				t.Fatal("failed response")
			}
			resp, err := http.ReadResponse(bufio.NewReader(&wire), req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || !bytes.Equal(body, data) || resp.ContentLength != int64(n) || resp.Header.Get("Content-Type") != media {
				t.Fatalf("incorrect response for %s, %d bytes", media, n)
			}
			w.reset()
			if w.policy.BodySize != 0 {
				t.Fatal("size hint leaked to the next response")
			}
		}
	}
}

func TestBodySizeHintOnlyControlsReservation(t *testing.T) {
	for _, tc := range []struct {
		head         bool
		status, hint int
	}{
		{true, 200, localBodyLimit},
		{false, 201, localBodyLimit},
		{false, 200, localBodyLimit + 1},
		{false, 200, 1 << 30},
		{false, 200, 232},
	} {
		w := response{head: tc.head}
		w.policy = webpolicy.BufferedHeaders{RequestID: "abc", Media: "application/json", BodySize: tc.hint}
		w.WriteHeader(tc.status)
		if (tc.head || tc.status != 200 || tc.hint > localBodyLimit) && w.wire.Cap() > 512 {
			t.Fatal("unexpected body reservation", tc)
		}
		if _, err := w.Write([]byte("{}")); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if !w.send(&buf, false) || !bytes.Contains(buf.Bytes(), []byte("\r\nContent-Length: 2\r\n")) {
			t.Fatalf("hint changed wire length for %+v: %s", tc, &buf)
		}
	}
}

func TestSmallFrameGrowthOnReuse(t *testing.T) {
	var w response
	for i, n := range []int{11, 232, 11, 232, 4096} {
		w.reset()
		w.policy = webpolicy.BufferedHeaders{RequestID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Media: "application/json", BodySize: n}
		w.WriteHeader(200)
		body := bytes.Repeat([]byte("a"), n)
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
		if i == 1 && (w.wire.Cap() <= 512 || w.wire.Cap() >= 1024) {
			t.Fatalf("unexpected capacity %d for %d bytes", w.wire.Cap(), w.wire.Len())
		}
		var buf bytes.Buffer
		if !w.send(&buf, false) || !bytes.HasSuffix(buf.Bytes(), body) || !bytes.Contains(buf.Bytes(), []byte("X-Request-Id: ABCDEFGHIJKLMNOPQRSTUVWXYZ\r\n")) {
			t.Fatal("damaged response after resize", n)
		}
	}
}

func TestAlternatingPolicyMedia(t *testing.T) {
	var w response
	for i, media := range []string{"application/json", "text/html; charset=utf-8", "application/json"} {
		w.reset()
		id := "request" + strconv.Itoa(i)
		w.policy = webpolicy.BufferedHeaders{Media: media, RequestID: id}
		code := 200 + i%2
		w.WriteHeader(code)
		if _, err := w.Write([]byte("42")); err != nil {
			t.Fatal(err)
		}
		c := new(bufferConn)
		if !w.send(c, false) {
			t.Fatal("send failed")
		}
		r, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil || string(body) != "42" || r.StatusCode != code || len(r.Header.Values("X-Request-Id")) != 1 || r.Header.Get("X-Request-Id") != id || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != media || r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unexpected response: %d %v %q (%v)", r.StatusCode, r.Header, body, err)
		}
	}
}
