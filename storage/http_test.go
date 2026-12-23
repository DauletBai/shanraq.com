package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/url"
	"testing"
	"time"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
)

func TestFileRoutes(t *testing.T) {
	s := local(t, Options{SigningKey: bytes.Repeat([]byte{5}, 32)})
	owner := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	other := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	routes := new(web.Routes)
	s.Register(routes, func(ctx context.Context, d [32]byte) (auth.Principal, error) {
		p := auth.Principal{Permissions: []string{"files:read", "files:write", "files:share"}, Expires: time.Now().Add(time.Hour)}
		switch d {
		case sha256.Sum256([]byte(owner)):
			p.Subject = "alice"
		case sha256.Sum256([]byte(other)):
			p.Subject = "bob"
		default:
			return p, auth.ErrInvalid
		}
		return p, nil
	})
	handle := routes.Compile()
	do := func(method, path, token string, want int) *web.Response {
		t.Helper()
		u, err := url.Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		r := web.RequestForTest(t.Context(), method, u, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if u.Path == "/files" && method == "POST" {
			var b bytes.Buffer
			writer := multipart.NewWriter(&b)
			field, err := writer.CreateFormFile("file", "sample.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = field.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			if err = writer.Close(); err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", writer.FormDataContentType())
			r.Body = b.Bytes()
		}
		w := web.NewResponse("test")
		handle(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d, want %d", method, u.Path, w.Code, want)
		}
		return w
	}
	do("GET", "/files", "", 401)
	do("POST", "/files?visibility=public", owner, 403)
	var f File
	if err := json.Unmarshal(do("POST", "/files", owner, 201).Body.Bytes(), &f); err != nil || f.Public || f.ID == "" {
		t.Fatal(f, err)
	}
	path := "/files/" + f.ID
	do("GET", path, other, 404)
	do("DELETE", path, other, 404)
	do("GET", "/public"+path, "", 404)
	do("POST", "/files/link/"+f.ID, other, 404)
	var link Link
	if err := json.Unmarshal(do("POST", "/files/link/"+f.ID, owner, 200).Body.Bytes(), &link); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*web.Response{do("GET", path, owner, 200), do("GET", link.URL, "", 200)} {
		if w.Body.String() != "hello" || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("download")
		}
	}
	do("GET", link.URL+"x", "", 404)
	do("GET", link.URL+"&expires=1", "", 404)
	now := s.now
	s.now = func() time.Time { return link.Expires }
	do("GET", link.URL, "", 404)
	s.now = now
	do("DELETE", path, owner, 204)
	do("GET", link.URL, "", 404)
}
