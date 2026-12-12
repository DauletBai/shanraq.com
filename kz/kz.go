// Package kz supplies optional Kazakhstan-specific presentation helpers.
package kz

import (
	"net/http"
	"strconv"
	"strings"
)

// Language selects kk, ru or en. An explicit ?lang= overrides the browser.
// For matching primary tags the first highest positive quality wins.
// Unrecognized preferences fall back to Kazakh.
func Language(r *http.Request) string {
	if lang := primary(r.URL.Query().Get("lang")); lang != "" {
		return lang
	}
	best, quality := "kk", 0.0
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, params, ok := strings.Cut(part, ";")
		lang := primary(tag)
		if lang == "" {
			continue
		}
		q := 1.0
		if ok {
			key, value, found := strings.Cut(strings.TrimSpace(params), "=")
			if !found || !strings.EqualFold(key, "q") {
				continue
			}
			var err error
			q, err = strconv.ParseFloat(value, 64)
			if err != nil {
				continue
			}
		}
		if q > quality && q <= 1 {
			best, quality = lang, q
		}
	}
	return best
}

func primary(tag string) string {
	lang, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
	switch lang {
	case "kk", "ru", "en":
		return lang
	}
	return ""
}

// Localize sets response headers for language-dependent content.
func Localize(w http.ResponseWriter, r *http.Request) string {
	lang := Language(r)
	w.Header().Add("Vary", "Accept-Language")
	w.Header().Set("Content-Language", lang)
	return lang
}

// Tenge formats prices with non-breaking spaces. One Kazakhstani tenge (KZT) equals 100 tiyn.
// For example, Tenge(123450) returns "1 234,50 ₸".
func Tenge(tiyn int64) string {
	digits := strconv.FormatInt(tiyn, 10)
	var b strings.Builder
	if tiyn < 0 {
		b.WriteByte('-')
		digits = digits[1:]
	}
	if len(digits) < 3 {
		digits = strings.Repeat("0", 3-len(digits)) + digits
	}
	split := len(digits) - 2
	for i := 0; i < split; i++ {
		if i > 0 && (split-i)%3 == 0 {
			b.WriteRune('\u00a0')
		}
		b.WriteByte(digits[i])
	}
	if digits[split:] != "00" {
		b.WriteByte(',')
		b.WriteString(digits[split:])
	}
	b.WriteString("\u00a0₸")
	return b.String()
}
