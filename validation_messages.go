package shanraq

import (
	"context"
	"net/http"
)

type validationKey struct{}

// ValidationTranslator returns the language and user-facing messages for
// field error codes. Treat the fields map as read-only.
type ValidationTranslator func(*http.Request, map[string]string) (string, map[string]string)

// WithValidationMessages adds messages to validation failures only.
// Successful requests and the original field codes remain unchanged.
func WithValidationMessages(translate ValidationTranslator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), validationKey{}, translate)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func problemResponse(w http.ResponseWriter, r *http.Request, p *Problem) any {
	if p.Status != http.StatusUnprocessableEntity || p.Code != "validation_failed" || len(p.Fields) == 0 {
		return p
	}
	translate, _ := r.Context().Value(validationKey{}).(ValidationTranslator)
	if translate == nil {
		return p
	}
	lang, messages := translate(r, p.Fields)
	w.Header().Add("Vary", "Accept-Language")
	if lang != "" {
		w.Header().Set("Content-Language", lang)
	}
	return struct {
		*Problem
		Messages map[string]string `json:"messages,omitempty"`
	}{p, messages}
}
