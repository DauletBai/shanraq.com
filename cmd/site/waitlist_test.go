package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/api"
)

func testInterest(t *testing.T, dir string) (*waitlist, http.Handler) {
	t.Helper()
	l, err := openWaitlist(t.Context(), dir, true)
	if err != nil {
		t.Fatal(err)
	}
	m := new(shanraq.Mux)
	return l, siteWithInterest(t.Context(), m, api.New(m, "Tea API", "v1"), true, l)
}

func interestRequest(t *testing.T, h http.Handler, form string, cookie *http.Cookie, code int) *httptest.ResponseRecorder {
	t.Helper()
	method := "GET"
	if form != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, "https://shanraq.com"+waitPath, strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://shanraq.com")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != code || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || strings.Contains(w.Body.String(), "test@example.com") {
		t.Fatalf("response %d, want %d", w.Code, code)
	}
	if code == 200 && (w.Header().Get("Referrer-Policy") != "same-origin" || !strings.Contains(w.Body.String(), "</html>")) {
		t.Fatal("incomplete page")
	}
	return w
}

const signupBody = "action=join&email=test@example.com&consent=yes&platform=Linux&use=client"

func TestInterestLifecycle(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l, h := testInterest(t, dir)
	interestRequest(t, h, "", nil, 200)
	w := interestRequest(t, h, signupBody, nil, 303)
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || len(l.entries) != 1 || cookie.MaxAge != 7776000 {
		t.Fatal("missing private receipt")
	}
	if !strings.Contains(interestRequest(t, h, "", cookie, 200).Body.String(), "Request received") {
		t.Fatal("missing confirmation")
	}
	info, err := os.Stat(l.path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file mode", err)
	}
	data, err := os.ReadFile(l.path)
	if err != nil || strings.Contains(string(data), cookie.Value) {
		t.Fatal("receipt must be hashed")
	}
	l, h = testInterest(t, dir)
	other := interestRequest(t, h, strings.ReplaceAll(signupBody, "test@", "TEST@"), nil, 303).Result().Cookies()[0]
	interestRequest(t, h, "action=withdraw", other, 303)
	if len(l.entries) != 1 || l.entries[0].Platform != "Linux" || l.entries[0].Use != "client" {
		t.Fatal("duplicate changed original")
	}
	interestRequest(t, h, "action=withdraw", cookie, 303)
	if len(l.entries) != 0 {
		t.Fatal("withdrawal failed")
	}
	interestRequest(t, h, signupBody, nil, 303)
	if err := l.update(time.Now().Add(lifetime), nil, ""); err != nil || len(l.entries) != 0 {
		t.Fatal("retention", err)
	}
}

func TestInterestRejectsInvalidRequests(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l, h := testInterest(t, dir)
	r := httptest.NewRequest("POST", waitPath, strings.NewReader(signupBody))
	r.Header.Set("Origin", "https://studio.shanraq.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("unexpected origin")
	}
	interestRequest(t, h, strings.Repeat("x", 3000), nil, 400)
	for _, s := range []string{"action=join", "action=join&email=test@example.com", "action=join&consent=yes&email=wrong", strings.Replace(signupBody, "Linux", "other", 1), strings.Replace(signupBody, "client", "unexpected", 1)} {
		interestRequest(t, h, s, nil, 422)
	}
	interestRequest(t, h, signupBody, nil, 429)
	if len(l.entries) != 0 {
		t.Fatal("unexpected signup")
	}
	if err := os.WriteFile(filepath.Join(dir, "registrations.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openWaitlist(t.Context(), dir, true); err == nil {
		t.Fatal("corrupt snapshot accepted")
	}
}

func TestModuleLookup(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	for _, path := range []string{"/", "/go", "/rust", "/cmd/shnrq", "/auth"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path+"?go-get=1", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `name="go-import" content="shanraq.com git https://github.com/DauletBai/shanraq.com"`) {
			t.Fatal(path)
		}
	}
}
