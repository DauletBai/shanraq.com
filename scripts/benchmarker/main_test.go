package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContract(t *testing.T) {
	s := httptest.NewServer(routes())
	defer s.Close()
	check := func(method, path, media, data string, code int, want string) {
		t.Helper()
		req, err := http.NewRequest(method, s.URL+path, strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if media != "" {
			req.Header.Set("Content-Type", media)
		}
		if data != "" {
			req.ContentLength = -1
		} // Exercise chunked uploads.
		res, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != code || res.Uncompressed || res.Header.Get("Content-Encoding") != "" || (code == 200 && (string(body) != want || (want != "" && res.Header.Get("Content-Type") != "application/json"))) {
			t.Fatalf("%s %s: HTTP %d, %.120q, %v", method, path, res.StatusCode, body, err)
		}
	}
	check("GET", "/", "", "", 200, "")
	check("POST", "/user", "", "", 200, "")
	check("GET", "/user/000000%34%32", "", "", 200, `{"id":"00000042"}`)
	check("GET", "/user/100?i=00000000", "", "", 400, "")
	check("GET", "/serialization?seed=abcdabcd", "", "", 200, "["+strings.TrimSuffix(strings.Repeat(`{"seed":"abcdabcd"},`, 100), ",")+"]")
	for _, q := range []string{"", "seed=abcdefgh&%73eed=abcdefgh", "seed=abcd1234", "seed=abcdefgh&x=y"} {
		check("GET", "/serialization?"+q, "", "", 400, "")
	}
	data := `{"items":[` + strings.Repeat(`{"id":2.0,"name":"ok"},`, 99) + `{"id":1}]}`
	for _, ct := range []string{"application/json; charset=utf-8", "application/problem+json", "text/x-json", "application/jsonrequest"} {
		check("POST", "/deserialization", ct, data, 200, `{"count":100,"checksum":199}`)
	}
	for _, v := range []string{"null", "true", `"1"`, "1.1", "-1", "1000001"} {
		check("POST", "/deserialization", "application/json", strings.Replace(data, ":1}", ":"+v+"}", 1), 400, "")
	}
	check("POST", "/deserialization", "text/plain", "bad", 415, "")
	check("POST", "/deserialization", "application/json", data+"[]", 400, "")
	check("POST", "/deserialization?q=1", "application/json", data, 400, "")
	check("POST", "/upload", "", "", 415, "")
	check("POST", "/upload", "multipart/form-data", "", 400, "")
	for _, tc := range []struct{ size, files, code int }{{0, 1, 200}, {262144, 1, 200}, {3, 2, 400}, {0, 0, 400}} {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		content := bytes.Repeat([]byte{0xff}, tc.size)
		for range tc.files {
			w, err := m.CreateFormFile("file", "a.bin")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Write(content); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		sample := "255"
		if tc.size == 0 {
			sample = "null"
		}
		want := fmt.Sprintf(`{"first_byte":%s,"last_byte":%s,"checksum":"%x"}`, sample, sample, sha256.Sum256(content))
		check("POST", "/upload", m.FormDataContentType(), b.String(), tc.code, want)
	}
}
