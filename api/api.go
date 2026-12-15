// Package api registers versioned JSON resources and their OpenAPI contracts.
package api

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"shanraq.com"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
	"shanraq.com/resource"
)

// Store shares CRUD with the original resource and adds a bounded query.
type Store[T, Input any] interface {
	resource.Store[T, Input]
	Search(context.Context, Query[T]) ([]T, error)
}

// Page carries an opaque continuation token. An empty token ends the list.
type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next_cursor"`
}

func pageEncoder[T any]() respond.Encoder[Page[T]] {
	list := respond.ListEncoder[T]()
	if list == nil {
		return nil
	}
	return func(dst []byte, page Page[T]) ([]byte, error) {
		dst, err := list(append(dst, `{"items":`...), page.Items)
		if err != nil {
			return nil, err
		}
		dst, err = jsontext.AppendQuote(append(dst, `,"next_cursor":`...), page.Next)
		if err != nil {
			return nil, err
		}
		return append(dst, '}'), nil
	}
}

// API belongs to one mux and major version. Register resources at startup.
type API struct {
	mux            shanraq.Registrar
	title, version string
	paths, schemas object
}

var versionName = regexp.MustCompile(`^v[1-9][0-9]*$`)

// New creates an API under /api/{version}. A version has the form v1 or v2.
func New(mux shanraq.Registrar, title, version string) *API {
	if mux == nil || title == "" || !versionName.MatchString(version) {
		panic("api: expected a mux, title and version such as v1")
	}
	return &API{mux, title, version, object{}, object{"Problem": problemSchema()}}
}

// Register mounts five operations and describes their inputs and outputs.
// read decodes a full replacement and performs application validation.
func Register[T, Input any](a *API, name string, store Store[T, Input], read func(*http.Request) (Input, error), id func(T) int64, columns ...Field[T]) {
	if !identifier.MatchString(name) || store == nil || read == nil || id == nil || len(columns) == 0 {
		panic("api: invalid resource")
	}
	if len(a.paths) == 0 {
		a.mux.HandleFunc("/api/"+a.version+"/", func(w http.ResponseWriter, r *http.Request) {
			WriteProblem(w, r, problem(404, "not_found"))
		})
	}
	base := "/api/" + a.version + "/" + name
	fields := append([]Field[T]{Column("id", id)}, columns...)
	describe(a, base, name, fields)
	query := routeQuery(base, fields, id)
	a.mux.Handle("GET "+base, respond.Encoded(200, func(r *http.Request) (Page[T], error) {
		var page Page[T]
		q, err := query(r.URL.RawQuery)
		if err != nil {
			return page, err
		}
		rows, err := store.Search(r.Context(), q)
		if err != nil {
			return page, err
		}
		if len(rows) > q.limit {
			page.Next, err = q.next(rows[q.limit-1])
			rows = rows[:q.limit]
		}
		page.Items = rows
		return page, err
	}, WriteProblem, pageEncoder[T]()))
	a.mux.Handle("POST "+base, endpoint(201, func(r *http.Request) (T, error) {
		in, err := read(r)
		if err != nil {
			var zero T
			return zero, err
		}
		return store.Create(r.Context(), in)
	}))
	item := base + "/{id}"
	a.mux.Handle("GET "+item, byID(200, func(r *http.Request, key int64) (T, error) {
		return store.Get(r.Context(), key)
	}))
	a.mux.Handle("PUT "+item, byID(200, func(r *http.Request, key int64) (T, error) {
		in, err := read(r)
		if err != nil {
			var zero T
			return zero, err
		}
		return store.Update(r.Context(), key, in)
	}))
	a.mux.Handle("DELETE "+item, byID(204, func(r *http.Request, key int64) (struct{}, error) {
		return struct{}{}, store.Delete(r.Context(), key)
	}))
	// Explicit fallbacks keep method errors in the same problem format.
	for pattern, allow := range map[string]string{base: "GET, HEAD, POST", item: "DELETE, GET, HEAD, PUT"} {
		a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allow)
			WriteProblem(w, r, problem(405, "method_not_allowed"))
		})
	}
}

func byID[T any](status int, fn func(*http.Request, int64) (T, error)) http.HandlerFunc {
	return endpoint(status, func(r *http.Request) (T, error) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			var zero T
			return zero, problem(400, "invalid_id")
		}
		return fn(r, id)
	})
}

func endpoint[T any](status int, fn func(*http.Request) (T, error)) http.HandlerFunc {
	return respond.JSON(status, fn, WriteProblem)
}

func problem(status int, code string) error { return &shanraq.Problem{Status: status, Code: code} }

// WriteProblem returns RFC 9457 problem details. The code and fields are stable
// machine-readable extensions. Unexpected errors stay in server logs.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	p, ok := errors.AsType[*shanraq.Problem](err)
	if errors.Is(err, resource.ErrNotFound) {
		p = &shanraq.Problem{Status: 404, Code: "not_found"}
	} else if !ok || p == nil || p.Status < 400 || p.Status > 499 {
		observe.Logger(r.Context()).ErrorContext(r.Context(), "API request failed", "route", r.Pattern, "error", err)
		p = &shanraq.Problem{Status: 500, Code: "internal_error"}
	}
	// Commit the status only after the full problem document is available.
	body, encodeErr := json.Marshal(struct {
		Type      string            `json:"type"`
		Title     string            `json:"title"`
		Status    int               `json:"status"`
		Code      string            `json:"code"`
		Fields    map[string]string `json:"fields,omitempty"`
		RequestID string            `json:"request_id,omitempty"`
	}{"about:blank", http.StatusText(p.Status), p.Status, p.Code, p.Fields, observe.RequestID(r.Context())})
	status := p.Status
	if encodeErr != nil {
		observe.Logger(r.Context()).ErrorContext(r.Context(), "cannot encode API problem", "route", r.Pattern, "error", encodeErr)
		status = http.StatusInternalServerError
		body = []byte(`{"type":"about:blank","title":"Internal Server Error","status":500,"code":"internal_error"}`)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
