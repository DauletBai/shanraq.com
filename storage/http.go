package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"shanraq.com"
	"shanraq.com/auth"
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

func (s *Store) validLink(r *http.Request) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(s.options.SigningKey) == 0 || len(q) != 2 || len(q["expires"]) != 1 || len(q["signature"]) != 1 {
		return false
	}
	stamp := q.Get("expires")
	expires, err := strconv.ParseInt(stamp, 10, 64)
	return err == nil && s.now().Unix() < expires && hmac.Equal([]byte(q.Get("signature")), []byte(s.signature(r.PathValue("id"), stamp)))
}

func problem(err error) error {
	var limit *http.MaxBytesError
	switch {
	case errors.Is(err, ErrTooLarge), errors.As(err, &limit):
		return &shanraq.Problem{Status: 413, Code: "file_too_large"}
	case errors.Is(err, ErrName):
		return &shanraq.Problem{Status: 422, Code: "invalid_filename"}
	case errors.Is(err, ErrType):
		return &shanraq.Problem{Status: 415, Code: "unsupported_file"}
	case errors.Is(err, ErrPixels):
		return &shanraq.Problem{Status: 413, Code: "image_too_large"}
	case errors.Is(err, ErrNotFound):
		return &shanraq.Problem{Status: 404, Code: "file_not_found"}
	default:
		return err
	}
}

// Register binds authenticated owner operations, public downloads and optional
// signed links. Only the server-side identity supplies the owner.
func (s *Store) Register(mux shanraq.Registrar, sessions *auth.Sessions) {
	read := sessions.Require("files:read")
	write := sessions.Require("files:write")
	mux.Handle("POST /files", write(http.HandlerFunc(s.upload)))
	mux.Handle("GET /files", read(shanraq.JSON(200, func(r *http.Request) (Page, error) {
		owner, _ := auth.Subject(r.Context())
		var before int64
		if q := r.URL.Query().Get("before"); q != "" {
			n, err := strconv.ParseInt(q, 10, 64)
			if err != nil || n < 1 {
				return Page{}, &shanraq.Problem{Status: 400, Code: "invalid_cursor"}
			}
			before = n
		}
		return s.List(r.Context(), owner, before)
	})))
	mux.Handle("GET /files/{id}", read(s.download("owner")))
	mux.Handle("GET /files/{id}/preview", read(s.download("preview")))
	mux.Handle("GET /public/files/{id}", s.download("public"))
	mux.Handle("DELETE /files/{id}", write(shanraq.JSON(204, func(r *http.Request) (struct{}, error) {
		owner, _ := auth.Subject(r.Context())
		return struct{}{}, problem(s.Delete(r.Context(), owner, r.PathValue("id")))
	})))
	if len(s.options.SigningKey) > 0 {
		mux.Handle("GET /shared/files/{id}", s.download("shared"))
		mux.Handle("POST /files/{id}/link", sessions.Require("files:read", "files:share")(shanraq.JSON(200, func(r *http.Request) (Link, error) {
			owner, _ := auth.Subject(r.Context())
			link, err := s.TemporaryURL(r.Context(), owner, r.PathValue("id"))
			return link, problem(err)
		})))
	}
}

func (s *Store) upload(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.Current(r.Context())
	visibility := r.URL.Query().Get("visibility")
	if visibility != "" && visibility != "private" && visibility != "public" {
		shanraq.WriteError(w, r, &shanraq.Problem{Status: 400, Code: "invalid_visibility"})
		return
	}
	if visibility == "public" && !user.Can("files:publish") {
		shanraq.WriteError(w, r, &shanraq.Problem{Status: 403, Code: "forbidden"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.options.MaxBytes+(32<<10))
	name, b, err := s.multipart(r)
	if err != nil {
		shanraq.WriteError(w, r, problem(err))
		return
	}
	shanraq.JSON(201, func(r *http.Request) (File, error) {
		f, err := s.save(r.Context(), user.Username, name, b, visibility == "public")
		return f, problem(err)
	}).ServeHTTP(w, r)
}

func (s *Store) multipart(r *http.Request) (string, []byte, error) {
	invalid := &shanraq.Problem{Status: 400, Code: "expected_one_file"}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/form-data" {
		return "", nil, invalid
	}
	reader, err := r.MultipartReader()
	if err != nil {
		return "", nil, invalid
	}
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
		var limit *http.MaxBytesError
		if errors.Is(err, ErrTooLarge) || errors.As(err, &limit) {
			return "", nil, ErrTooLarge
		}
		return "", nil, invalid
	}
	if _, err = reader.NextRawPart(); err != io.EOF {
		return "", nil, invalid
	}
	return params["filename"], data, nil
}

func (s *Store) download(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		if mode == "shared" && !s.validLink(r) {
			shanraq.WriteError(w, r, problem(ErrNotFound))
			return
		}
		rec, err := s.lookup(r.Context(), r.PathValue("id"))
		if err != nil {
			shanraq.WriteError(w, r, problem(err))
			return
		}
		owner, _ := auth.Subject(r.Context())
		if (mode == "public" && !rec.Public) || ((mode == "owner" || mode == "preview") && rec.owner != owner) {
			shanraq.WriteError(w, r, problem(ErrNotFound))
			return
		}
		data, err := s.load(r.Context(), rec.File)
		if err != nil {
			shanraq.WriteError(w, r, problem(err))
			return
		}
		disposition, name, typ := "attachment", rec.Name, rec.Type
		if mode == "preview" {
			data, err = Thumbnail(data, 320)
			if err != nil {
				shanraq.WriteError(w, r, problem(err))
				return
			}
			disposition, name, typ = "inline", "preview.png", "image/png"
		}
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
		http.ServeContent(w, r, name, rec.Created, bytes.NewReader(data))
	}
}
