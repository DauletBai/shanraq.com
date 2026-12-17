package observe_test

import (
	"context"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/observe"
	"shanraq.com/security"
)

func TestBufferedFraming(t *testing.T) {
	const size = 8192
	m := observe.New(observe.Options{})
	server := context.WithValue(t.Context(), http.ServerContextKey, new(http.Server))
	for _, tc := range []struct {
		name, method            string
		major, minor, status, n int
		want                    string
	}{
		{"threshold", "GET", 1, 1, 200, size, "8192"},
		{"below", "GET", 1, 1, 200, size - 1, ""},
		{"created", "POST", 1, 1, 201, size, "8192"},
		{"accepted", "POST", 1, 1, 202, size, "8192"},
		{"created small", "POST", 1, 1, 201, size - 1, ""},
		{"accepted multiplexed", "POST", 2, 0, 202, size, ""},
		{"other status", "GET", 1, 1, 203, size, ""},
		{"partial", "GET", 1, 1, 206, size, ""},
		{"failed", "GET", 1, 1, 422, size, ""},
		{"connect", "CONNECT", 1, 1, 200, size, ""},
		{"old protocol", "GET", 1, 0, 200, size, ""},
		{"multiplexed", "GET", 2, 0, 200, size, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(server, tc.method, "/", nil)
			r.ProtoMajor, r.ProtoMinor = tc.major, tc.minor
			w := httptest.NewRecorder()
			s := strings.Repeat("x", tc.n-2)
			m.HTTP(shanraq.JSON(tc.status, func(*http.Request) (string, error) { return s, nil })).ServeHTTP(w, r)
			if w.Code != tc.status || w.Body.Len() != tc.n || w.Header().Get("Content-Length") != tc.want {
				t.Fatal(w.Code, w.Body.Len(), w.Header())
			}
		})
	}
	payload := strings.Repeat("a", size)
	h := m.HTTP(shanraq.HTML(template.Must(template.New("page").Parse("{{.}}")), "page", func(*http.Request) (string, error) { return payload, nil }))
	for _, key := range []string{"Content-Encoding", "content-encoding", "CONTENT-LENGTH", "Transfer-Encoding", "Trailer", http.TrailerPrefix + "Digest", "Content-Range", "Upgrade"} {
		w := httptest.NewRecorder()
		w.Header()[key] = []string{"custom"}
		h.ServeHTTP(w, httptest.NewRequestWithContext(server, "GET", "/", nil))
		if _, ok := w.Header()["Content-Length"]; ok || w.Header()[key][0] != "custom" {
			t.Fatalf("overrode %s: %v", key, w.Header())
		}
	}
	w := httptest.NewRecorder()
	w.Header()["Content-Length"] = nil
	h.ServeHTTP(w, httptest.NewRequestWithContext(server, "GET", "/", nil))
	if w.Header()["Content-Length"] != nil {
		t.Fatal("overrode suppressed length")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Header().Get("Content-Length") != "" {
		t.Fatal("framed a custom transport")
	}
}

func TestBufferedLengthIsolation(t *testing.T) {
	server := context.WithValue(t.Context(), http.ServerContextKey, new(http.Server))
	m := observe.New(observe.Options{})
	var previous http.Header
	var previousSize string
	for i, n := range []int{8192, 8192, 16385, 8192, 32768, 32768} {
		w := httptest.NewRecorder()
		if i%2 != 0 {
			w.Header()["X-Content-Type-Options"] = []string{"other", "extra"}
		}
		payload := strings.Repeat("a", n-2)
		h := shanraq.JSON(200+i%3, func(*http.Request) (string, error) { return payload, nil })
		m.HTTP(security.Protect(h)).ServeHTTP(w, httptest.NewRequestWithContext(server, "GET", "/", nil))
		actual := w.Header()
		if w.Body.Len() != n || actual.Get("Content-Length") != strconv.Itoa(n) ||
			actual.Get("Content-Type") != "application/json" || actual.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("size %d, headers %v", n, actual)
		}
		for _, key := range []string{"Content-Type", "Content-Length", "X-Content-Type-Options"} {
			if v := actual[key]; len(v) != 1 || cap(v) != 1 {
				t.Fatalf("unexpected %s storage", key)
			}
		}
		actual["Content-Type"][0] = "changed"
		actual["X-Content-Type-Options"][0] = "changed"
		if actual.Get("Content-Length") != strconv.Itoa(n) ||
			previous != nil && previous.Get("Content-Length") != previousSize {
			t.Fatal("header values overlap")
		}
		previous, previousSize = actual, strconv.Itoa(n)
	}
}

func TestBufferedPostKeepAlive(t *testing.T) {
	payload := strings.Repeat("К", 8192)
	want := `"` + payload + `"`
	mux := http.NewServeMux()
	peers := make(chan string, 1)
	for _, status := range []int{http.StatusCreated, http.StatusAccepted} {
		mux.Handle("POST /"+strconv.Itoa(status), shanraq.JSON(status, func(r *http.Request) (string, error) {
			peers <- r.RemoteAddr
			_, err := io.Copy(io.Discard, r.Body)
			return payload, err
		}))
	}
	s := httptest.NewServer(observe.New(observe.Options{}).HTTP(mux))
	defer s.Close()
	var peer string
	for _, code := range []int{201, 202, 201} {
		res, err := s.Client().Post(s.URL+"/"+strconv.Itoa(code), "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != code || string(body) != want || res.Close ||
			res.ContentLength != int64(len(want)) || len(res.TransferEncoding) != 0 {
			t.Fatalf("status %d: length %d, transfer %v, read %v", res.StatusCode, res.ContentLength, res.TransferEncoding, err)
		}
		addr := <-peers
		if peer != "" && peer != addr {
			t.Fatalf("POST connection changed from %s to %s", peer, addr)
		}
		peer = addr
	}
}

func TestBufferedHTTPConnection(t *testing.T) {
	// Use non-ASCII text to verify that the wire length counts encoded bytes.
	body := strings.Repeat("К", 8192)
	page := shanraq.HTML(template.Must(template.New("index").Parse("{{.}}")), "index", func(*http.Request) (string, error) { return body, nil })
	mux := http.NewServeMux()
	mux.Handle("GET /page", page)
	mux.HandleFunc("GET /trailer", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Trailer", "X-Check")
		page(w, r)
		w.Header().Set("X-Check", "complete")
	})
	m := observe.New(observe.Options{})
	s := httptest.NewServer(m.HTTP(mux))
	defer s.Close()
	client := s.Client()
	for _, path := range []string{"/page", "/trailer", "/page"} {
		res, err := client.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || string(data) != body {
			t.Fatal(err, res.StatusCode, len(data))
		}
		if path == "/trailer" {
			if res.ContentLength != -1 || res.Trailer.Get("X-Check") != "complete" {
				t.Fatal(res.ContentLength, res.Trailer)
			}
		} else if res.Header.Get("Content-Length") != strconv.Itoa(len(body)) || len(res.TransferEncoding) != 0 {
			t.Fatal(res.Header, res.TransferEncoding)
		}
	}
	res, err := client.Head(s.URL + "/page")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if data, err := io.ReadAll(res.Body); err != nil || len(data) != 0 || res.ContentLength != int64(len(body)) {
		t.Fatal(err, len(data), res.ContentLength)
	}
	if got := m.Snapshot().Bytes; got != uint64(4*len(body)) {
		t.Fatal(got)
	}
}
