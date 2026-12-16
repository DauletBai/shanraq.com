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
		{"other status", "GET", 1, 1, 201, size, ""},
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
