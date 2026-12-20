// Command benchmarker serves the Web Frameworks Benchmark v2 contract.
// Run on an isolated test network only.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strings"

	shnrq "shanraq.com"
)

var (
	bad         = &shnrq.Problem{Status: 400, Code: "bad_request"}
	unsupported = &shnrq.Problem{Status: 415, Code: "unsupported_media_type"}
)

func routes() *shnrq.Mux {
	m := new(shnrq.Mux)
	empty := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }
	m.HandleFunc("GET /{$}", empty)
	m.HandleFunc("POST /user", empty)
	m.HandleFunc("GET /user/{id}", shnrq.JSON(200, user))
	m.HandleFunc("GET /serialization", shnrq.JSON(200, serialize))
	m.HandleFunc("POST /deserialization", shnrq.JSON(200, deserialize))
	m.HandleFunc("POST /upload", shnrq.JSON(200, upload))
	return m
}

func valid(s string, low, high byte) bool {
	if len(s) != 8 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < low || s[i] > high {
			return false
		}
	}
	return true
}

type account struct {
	ID string `json:"id"`
}

func user(r *http.Request) (account, error) {
	id := r.PathValue("id")
	if !valid(id, '0', '9') {
		return account{}, bad
	}
	return account{id}, nil
}

type entry struct {
	Seed string `json:"seed"`
}

func serialize(r *http.Request) ([]entry, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["seed"]) != 1 || !valid(q.Get("seed"), 'a', 'z') {
		return nil, bad
	}
	out := make([]entry, 100)
	seed := q.Get("seed")
	for i := range out {
		out[i].Seed = seed
	}
	return out, nil
}

type totals struct {
	Count    int `json:"count"`
	Checksum int `json:"checksum"`
}

func deserialize(r *http.Request) (totals, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	typ, sub, ok := strings.Cut(media, "/")
	if err != nil || !(media == "application/json" || media == "application/jsonrequest" || media == "text/x-json" ||
		(ok && typ != "" && len(sub) > 5 && strings.HasSuffix(sub, "+json"))) {
		return totals{}, unsupported
	}
	if r.URL.RawQuery != "" {
		return totals{}, bad
	}
	var data struct {
		Items []struct {
			ID *float64 `json:"id"`
		} `json:"items"`
	}
	if json.UnmarshalRead(http.MaxBytesReader(nil, r.Body, 1<<20), &data) != nil || len(data.Items) != 100 {
		return totals{}, bad
	}
	result := totals{Count: len(data.Items)}
	for _, item := range data.Items {
		if item.ID == nil || *item.ID < 0 || *item.ID > 1000000 || *item.ID != math.Trunc(*item.ID) {
			return totals{}, bad
		}
		result.Checksum += int(*item.ID)
	}
	return result, nil
}

type digest struct {
	First    *byte  `json:"first_byte"`
	Last     *byte  `json:"last_byte"`
	Checksum string `json:"checksum"`
}

func upload(r *http.Request) (digest, error) {
	raw := r.Header.Get("Content-Type")
	media, _, _ := strings.Cut(raw, ";")
	if !strings.EqualFold(strings.TrimSpace(media), "multipart/form-data") {
		return digest{}, unsupported
	}
	r.Body = http.MaxBytesReader(nil, r.Body, 2<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		return digest{}, bad
	}
	var out digest
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return digest{}, bad
		}
		if part.FormName() != "file" {
			continue
		}
		_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		filename, present := params["filename"]
		if err != nil || !present {
			return digest{}, bad
		}
		if filename == "" {
			continue
		}
		if out.Checksum != "" {
			return digest{}, bad
		}
		body, err := io.ReadAll(part)
		if err != nil {
			return digest{}, bad
		}
		sum := sha256.Sum256(body)
		out.Checksum = hex.EncodeToString(sum[:])
		if len(body) > 0 {
			first, last := body[0], body[len(body)-1]
			out.First, out.Last = &first, &last
		}
	}
	if out.Checksum == "" {
		return digest{}, bad
	}
	return out, nil
}

func main() {
	s := shnrq.NewServer(routes())
	s.Addr = ":3000"
	s.ErrorLog = log.New(io.Discard, "", 0)
	if err := s.ListenAndServe(); err != nil {
		panic(err)
	}
}
