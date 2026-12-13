package storage

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shanraq.com/auth"
)

func TestHTTP(t *testing.T) {
	s := local(t, Options{MaxBytes: 4096, SigningKey: bytes.Repeat([]byte{1}, 32)})
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	sessions, err := auth.NewSessions(auth.NewMemoryStore(), auth.SessionOptions{
		Roles:        map[string][]string{"writer": {"files:read", "files:write"}, "manager": {"files:publish", "files:share"}},
		DefaultRoles: []string{"writer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	sessions.Register(mux)
	s.Register(mux, sessions)
	do := func(r *http.Request, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d want %d: %.80s", r.Method, r.URL.Path, w.Code, code, w.Body.String())
		}
		return w
	}
	request := func(method, path string, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-Shanraq-Request", "1")
		return do(r, c, code)
	}
	login := func(name string) *http.Cookie {
		t.Helper()
		ctx := t.Context()
		if err := sessions.CreateUser(ctx, name, "test password for files"); err != nil {
			t.Fatal(err)
		}
		if name == "sam" {
			if err := sessions.SetAccess(ctx, name, auth.Access{Roles: []string{"writer", "manager"}}); err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequest("POST", "/auth/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"test password for files"}`, name)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Shanraq-Request", "1")
		return do(r, nil, 204).Result().Cookies()[0]
	}
	sam, lee := login("sam"), login("lee")
	upload := func(c *http.Cookie, query, name string, data []byte, count, code int) File {
		t.Helper()
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		for range count {
			part, err := writer.CreateFormFile("file", name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		writer.Close()
		r := httptest.NewRequest("POST", "/files"+query, &buf)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		r.Header.Set("X-Shanraq-Request", "1")
		w := do(r, c, code)
		var file File
		if code == 201 {
			if err := json.Unmarshal(w.Body.Bytes(), &file); err != nil || file.ID == "" {
				t.Fatal("upload response", err)
			}
		}
		return file
	}
	data := []byte("private data")
	request("GET", "/files", nil, 401)
	do(httptest.NewRequest("POST", "/files", nil), sam, 403)
	upload(lee, "?visibility=public", "file.txt", data, 1, 403)
	upload(sam, "", "../test.txt", data, 1, 422)
	upload(sam, "", "file.txt", data, 2, 400)
	upload(sam, "", "file.txt", bytes.Repeat([]byte("X"), 4097), 1, 413)
	upload(sam, "", "file.jpg", data, 1, 415)
	a := upload(sam, "", "Тест.txt", data, 1, 201)
	if a.Public || a.Name != "Тест.txt" {
		t.Fatal(a)
	}
	path := "/files/" + a.ID
	request("GET", path, nil, 401)
	request("GET", path, lee, 404)
	request("DELETE", path, lee, 404)
	request("POST", path+"/link", lee, 403)
	request("GET", "/public"+path, nil, 404)
	request("GET", path+"/preview", sam, 415)
	if w := request("GET", "/files?owner=sam", lee, 200); strings.Contains(w.Body.String(), a.ID) {
		t.Fatal("foreign list")
	}
	w := request("GET", path, sam, 200)
	if !bytes.Equal(w.Body.Bytes(), data) || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("bad download")
	}
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Range", "bytes=0-2")
	if w = do(r, sam, 206); w.Body.String() != "pri" {
		t.Fatal("bad range")
	}
	b := upload(sam, "?visibility=public", "photo.png", testImage(t, 16, 8, false), 1, 201)
	request("GET", "/public/files/"+b.ID, nil, 200)
	request("GET", "/files/"+b.ID+"/preview", lee, 404)
	if w = request("GET", "/files/"+b.ID+"/preview", sam, 200); w.Header().Get("Content-Type") != "image/png" {
		t.Fatal("preview")
	}
	var link Link
	w = request("POST", path+"/link", sam, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &link); err != nil || !link.Expires.Equal(now.Add(5*time.Minute)) {
		t.Fatal("bad link")
	}
	request("GET", link.URL, nil, 200)
	request("GET", link.URL+"x", nil, 404)
	request("GET", link.URL+"&expires=100", nil, 404)
	request("GET", strings.Replace(link.URL, a.ID, b.ID, 1), nil, 404)
	now = link.Expires
	request("GET", link.URL, nil, 404)
	link, err = s.TemporaryURL(t.Context(), "sam", a.ID)
	if err != nil {
		t.Fatal(err)
	}
	request("DELETE", path, sam, 204)
	request("GET", link.URL, nil, 404)
	request("GET", path, sam, 404)
	request("DELETE", "/files/"+b.ID, sam, 204)
	request("GET", "/public/files/"+b.ID, nil, 404)
	if p, err := s.List(t.Context(), "sam", 0); err != nil || len(p.Items) != 0 {
		t.Fatal("unexpected saved uploads")
	}
}

func TestBoundedRead(t *testing.T) {
	data := strings.NewReader(strings.Repeat("a", 1024))
	if _, err := readBounded(data, 16); err != ErrTooLarge {
		t.Fatal(err)
	}
	if offset, _ := data.Seek(0, io.SeekCurrent); offset != 17 {
		t.Fatal("read beyond limit")
	}
}
