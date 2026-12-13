package main

import (
	"encoding/json/v2"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shanraq.com/storage"
)

func TestMemberWorkflow(t *testing.T) {
	folder := t.TempDir()
	disk, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	h := routes(folder, disk)
	var cookie *http.Cookie
	request := func(method, path, body string, want int) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Shanraq-Request", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
		}
		return w.Result()
	}

	request("GET", "/", "", 200)
	request("GET", "/app.css", "", 200)
	request("GET", "/app.js", "", 200)
	request("GET", "/files.js", "", 200)
	request("GET", "/files", "", 401)
	request("GET", "/reports", "", 401)
	const data = `{"username":"member","password":"example passphrase"}`
	request("POST", "/auth/register", data, 201)
	cookies := request("POST", "/auth/login", data, 204).Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected a session cookie")
	}
	cookie = cookies[0]
	request("GET", "/auth/me", "", 200)
	request("GET", "/reports", "", 204)
	request("GET", "/files", "", 200)
	request("POST", "/demo/notifications?lang=en", "{}", 200)
	if files, err := os.ReadDir(folder); err != nil || len(files) != 0 {
		t.Fatal("sent mail before verification")
	}
	request("POST", "/auth/email/start", `{"email":"sam@example.test","password":"example passphrase"}`, 202)
	files, err := filepath.Glob(filepath.Join(folder, "message-*.txt"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing verification message")
	}
	msg, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	_, code, ok := strings.Cut(string(msg), "\n\n")
	if !ok {
		t.Fatal("bad verification message")
	}
	confirmation, err := json.Marshal(map[string]string{"token": strings.TrimSpace(code)})
	if err != nil {
		t.Fatal(err)
	}
	request("POST", "/auth/email/confirm", string(confirmation), 204)
	cookie = request("POST", "/auth/login", data, 204).Cookies()[0]
	for _, lang := range []string{"kk", "ru", "en"} {
		request("POST", "/demo/notifications?lang="+lang, "{}", 200)
	}
	files, err = filepath.Glob(filepath.Join(folder, "report-*.eml"))
	if err != nil || len(files) != 3 {
		t.Fatal("expected three simulated emails")
	}
	subjects := map[string]bool{"Есебіңіз дайын": true, "Ваш отчёт готов": true, "Your report is ready": true}
	for _, file := range files {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		email, err := mail.ReadMessage(f)
		if err != nil || email.Header.Get("To") != "sam@example.test" {
			t.Fatal("bad recipient")
		}
		subject, err := new(mime.WordDecoder).DecodeHeader(email.Header.Get("Subject"))
		if err != nil || !subjects[subject] {
			t.Fatal("bad translation")
		}
		delete(subjects, subject)
		typ, params, err := mime.ParseMediaType(email.Header.Get("Content-Type"))
		if err != nil || typ != "multipart/alternative" {
			t.Fatal("missing email alternatives")
		}
		parts := multipart.NewReader(email.Body, params["boundary"])
		for _, kind := range []string{"text/plain", "text/html"} {
			part, err := parts.NextPart()
			if err != nil || !strings.HasPrefix(part.Header.Get("Content-Type"), kind) {
				t.Fatal("invalid MIME part")
			}
			body, err := io.ReadAll(part)
			if err != nil || !strings.Contains(string(body), "member") {
				t.Fatal("missing personalized name")
			}
		}
	}
	request("GET", "/notifications", "", 200)
	request("POST", "/notifications/1/read", "{}", 204)
	request("GET", "/admin", "", 403)
	request("POST", "/auth/logout", "{}", 204)
	request("GET", "/reports", "", 401)
}
