package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
	"time"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
)

// Link is relative to the application origin. Anyone holding it can download.
type Link struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires_at"`
}

func (s *Store) signature(id, expiry string) string {
	digest := mac(s.options.SigningKey, "shanraq.files.v1\n"+id+"\n"+expiry)
	return base64.RawURLEncoding.EncodeToString(digest)
}

// TemporaryURL creates a time-limited download for an owner. Deletion revokes it.
func (s *Store) TemporaryURL(ctx context.Context, owner, id string) (Link, error) {
	if len(s.options.SigningKey) == 0 {
		return Link{}, errors.New("storage: links disabled")
	}
	if _, err := s.owned(ctx, owner, id); err != nil {
		return Link{}, err
	}
	expires := s.now().UTC().Add(s.options.LinkTTL).Truncate(time.Second)
	stamp := strconv.FormatInt(expires.Unix(), 10)
	path := "/shared/files/" + id + "?expires=" + stamp + "&signature=" + s.signature(id, stamp)
	return Link{path, expires}, nil
}

func (s *Store) validLink(r *web.Request) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(s.options.SigningKey) == 0 || len(q) != 2 || len(q["expires"]) != 1 || len(q["signature"]) != 1 {
		return false
	}
	stamp := q.Get("expires")
	expires, err := strconv.ParseInt(stamp, 10, 64)
	return err == nil && s.now().Unix() < expires && hmac.Equal([]byte(q.Get("signature")), []byte(s.signature(r.Param, stamp)))
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func problem(w *web.Response, err error) {
	switch {
	case errors.Is(err, ErrTooLarge), errors.Is(err, ErrPixels):
		web.Error(w, "File too large", 413)
	case errors.Is(err, ErrName):
		web.Error(w, "Invalid filename", 422)
	case errors.Is(err, ErrType):
		web.Error(w, "Unsupported file", 415)
	case errors.Is(err, ErrNotFound):
		web.Error(w, "Not found", 404)
	default:
		web.Error(w, "Storage unavailable", 503)
	}
}

// Register uses server-side grants for owner access. Set the listener body
// budget to the maximum upload plus multipart overhead. The preview and link
// routes put the variable segment last, as required by the JetHTTP router.
func (s *Store) Register(m *web.Routes, lookup auth.Lookup) {
	require := func(pattern string, fn func(*web.Response, *web.Request, string), permissions ...string) {
		check := auth.Bearer(lookup, permissions...)
		m.Handle(pattern, func(w *web.Response, r *web.Request) {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			owner, authorized := check(r.Context(), token)
			if !ok || !authorized {
				web.Error(w, "Unauthorized", 401)
				return
			}
			fn(w, r, owner)
		})
	}
	require("GET /files", func(w *web.Response, r *web.Request, owner string) {
		var before int64
		if raw := r.URL.Query().Get("before"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 1 {
				web.Error(w, "Invalid cursor", 400)
				return
			}
			before = n
		}
		page, err := s.List(r.Context(), owner, before)
		if err != nil {
			problem(w, err)
			return
		}
		web.JSON(w, 200, page)
	}, "files:read")
	require("DELETE /files/{id}", func(w *web.Response, r *web.Request, owner string) {
		if err := s.Delete(r.Context(), owner, r.Param); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}, "files:write")
	require("POST /files", func(w *web.Response, r *web.Request, owner string) {
		visibility := r.URL.Query()["visibility"]
		if len(visibility) > 1 || len(visibility) == 1 && visibility[0] != "private" && visibility[0] != "public" {
			web.Error(w, "Invalid visibility", 400)
			return
		}
		public := len(visibility) == 1 && visibility[0] == "public"
		if public {
			id, ok := auth.Bearer(lookup, "files:publish")(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			if !ok || id != owner {
				web.Error(w, "Forbidden", 403)
				return
			}
		}
		if int64(len(r.Body)) > s.options.MaxBytes+(32<<10) {
			problem(w, ErrTooLarge)
			return
		}
		name, data, err := s.multipart(r)
		if errors.Is(err, ErrTooLarge) {
			problem(w, err)
			return
		}
		if err != nil {
			web.Error(w, "Expected one file", 400)
			return
		}
		f, err := s.save(r.Context(), owner, name, data, public)
		if err != nil {
			problem(w, err)
			return
		}
		web.JSON(w, 201, f)
	}, "files:write")
	require("GET /files/{id}", s.download("owner"), "files:read")
	require("GET /files/preview/{id}", s.download("preview"), "files:read")
	m.Handle("GET /public/files/{id}", func(w *web.Response, r *web.Request) { s.download("public")(w, r, "") })
	if len(s.options.SigningKey) > 0 {
		m.Handle("GET /shared/files/{id}", func(w *web.Response, r *web.Request) { s.download("shared")(w, r, "") })
		require("POST /files/link/{id}", func(w *web.Response, r *web.Request, owner string) {
			link, err := s.TemporaryURL(r.Context(), owner, r.Param)
			if err != nil {
				problem(w, err)
				return
			}
			web.JSON(w, 200, link)
		}, "files:read", "files:share")
	}
}
func (s *Store) multipart(r *web.Request) (string, []byte, error) {
	invalid := errors.New("expected one file")
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/form-data" || params["boundary"] == "" {
		return "", nil, invalid
	}
	reader := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"])
	part, err := reader.NextRawPart()
	if err != nil {
		return "", nil, invalid
	}
	disposition, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil || disposition != "form-data" || params["name"] != "file" || params["filename"] == "" {
		return "", nil, invalid
	}
	data, err := readBounded(part, s.options.MaxBytes)
	if err != nil {

		if errors.Is(err, ErrTooLarge) {
			return "", nil, ErrTooLarge
		}
		return "", nil, invalid
	}
	if _, err = reader.NextRawPart(); err != io.EOF {
		return "", nil, invalid
	}
	return params["filename"], data, nil
}

func (s *Store) download(mode string) func(*web.Response, *web.Request, string) {
	return func(w *web.Response, r *web.Request, owner string) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		if mode == "shared" && !s.validLink(r) {
			problem(w, ErrNotFound)
			return
		}
		rec, err := s.lookup(r.Context(), r.Param)
		if err != nil {
			problem(w, err)
			return
		}

		if (mode == "public" && !rec.Public) || ((mode == "owner" || mode == "preview") && rec.owner != owner) {
			problem(w, ErrNotFound)
			return
		}
		data, err := s.load(r.Context(), rec.File)
		if err != nil {
			problem(w, err)
			return
		}
		disposition, name, typ := "attachment", rec.Name, rec.Type
		if mode == "preview" {
			data, err = Thumbnail(data, 320)
			if err != nil {
				problem(w, err)
				return
			}
			disposition, name, typ = "inline", "preview.png", "image/png"
		}
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
		w.Stream(bytes.NewReader(data), int64(len(data)))
	}
}
