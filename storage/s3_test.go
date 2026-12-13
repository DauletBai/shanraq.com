package storage

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSigV4(t *testing.T) {
	// AWS S3 documentation, "Example: GET Object", public test credentials.
	b, err := NewS3(S3Config{Endpoint: "https://s3.amazonaws.com", VirtualHost: true, Bucket: "examplebucket", Region: "us-east-1", AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	if err != nil {
		t.Fatal(err)
	}
	s := b.(*s3Backend)
	req, _ := http.NewRequest("GET", s.base+"/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	s.sign(req, nil, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	const want = "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if !strings.HasSuffix(req.Header.Get("Authorization"), "Signature="+want) {
		t.Fatal("signature mismatch")
	}
}

func TestS3Lifecycle(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.HasPrefix(r.URL.Path, "/demo/private/") || r.Header.Get("X-Amz-Security-Token") != "test-session" || !strings.Contains(r.Header.Get("Authorization"), "/eu-central-1/s3/aws4_request") {
			t.Error("incorrect S3 request")
		}
		data, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Amz-Content-Sha256") != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Error("bad payload digest")
		}
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" || r.Header.Get("Content-Type") != "text/plain" {
				t.Error("invalid PUT")
			}
			if _, ok := objects[r.URL.Path]; ok {
				w.WriteHeader(412)
				return
			}
			objects[r.URL.Path] = data
		case "GET":
			if strings.HasSuffix(r.URL.Path, "/redirect") {
				http.Redirect(w, r, "/wrong", 307)
				return
			}
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Write(data)
		case "DELETE":
			delete(objects, r.URL.Path)
			w.WriteHeader(204)
		default:
			t.Error("unexpected method")
		}
	}))
	defer server.Close()
	config := S3Config{Bucket: "demo", Endpoint: server.URL, Client: server.Client(), Region: "eu-central-1", AccessKey: "example", SecretKey: "test", SessionToken: "test-session"}
	b, err := NewS3(config)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(b, NewMemoryCatalog(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	f, err := s.Upload(ctx, "sam", "report.txt", strings.NewReader("Hello"), false)
	if err != nil {
		t.Fatal(err)
	}
	if b.put(ctx, f.key(), "text/plain", []byte("other")) == nil {
		t.Fatal("overwrote object")
	}
	_, body, err := s.Download(ctx, "sam", f.ID)
	if err != nil || !bytes.Equal(body, []byte("Hello")) {
		t.Fatal(err)
	}
	if _, err = b.get(ctx, f.key(), 2); !errors.Is(err, ErrTooLarge) {
		t.Fatal("large response")
	}
	if _, err = b.get(ctx, "private/redirect", 10); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatal("redirect followed")
	}
	if err = s.Delete(ctx, "sam", f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = b.get(ctx, f.key(), 10); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing object")
	}
	for _, origin := range []string{"http://example.test", "https://a:b@example.test", "https://example.test/a", "https://example.test?x=1"} {
		config.Endpoint = origin
		if _, err = NewS3(config); err == nil {
			t.Fatalf("accepted %s", origin)
		}
	}
}
