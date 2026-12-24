package main

import (
	"database/sql"
	"errors"
	"strings"

	"shanraq.com/jethttp/web"
)

func (s store) documents(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, "SELECT jsonb_object_agg(kind, to_jsonb(d)) FROM shanraq.tea_documents d")
}
func (s store) editDocument(r *web.Request, _ string) (any, error) {
	var form struct {
		Kind    string `json:"kind"`
		Action  string `json:"action"`
		Version int64  `json:"version"`
		Text    string `json:"text"`
	}
	if decodeLimit(r, &form, 128<<10) != nil || (form.Kind != "privacy" && form.Kind != "terms") {
		return nil, problem("invalid_document")
	}
	text := strings.TrimSpace(strings.ReplaceAll(form.Text, "\r\n", "\n"))
	if form.Action != "withdraw" && !validText(text, 20000) {
		return nil, problem("invalid_document")
	}
	var stmt string
	switch form.Action {
	case "save":
		stmt = "draft=$3"
	case "publish":
		if strings.ContainsAny(text, "[]") {
			return nil, problem("unfinished_document")
		}
		// Only the exact, previously saved draft may be published.
		stmt = "published=$3,published_at=now()"
	case "withdraw":
		stmt = "published='',published_at=NULL"
	default:
		return nil, problem("invalid_document")
	}
	args := []any{form.Kind, form.Version}
	if form.Action != "withdraw" {
		args = append(args, text)
	}
	where := "kind=$1 AND version=$2"
	if form.Action == "publish" {
		where += " AND draft=$3"
	}
	result, err := queryJSON(r.Context(), s.db, "UPDATE shanraq.tea_documents AS d SET version=version+1,"+stmt+" WHERE "+where+" RETURNING to_jsonb(d)", args...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("document_changed")
	}
	return result, err
}
