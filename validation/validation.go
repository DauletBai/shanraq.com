// Package validation checks typed values and collects stable field error codes.
package validation

import (
	"cmp"
	"net/mail"
	"slices"
	"strings"
	"unicode/utf8"
)

// Rule returns an empty string on success or a public error code on failure.
type Rule[T any] func(T) string

// Check records only the first failure for field in an initialized map.
// Rules run in order. A later check cannot overwrite an earlier failure.
func Check[T any](fields map[string]string, field string, value T, rules ...Rule[T]) {
	if fields[field] != "" {
		return
	}
	for _, rule := range rules {
		if code := rule(value); code != "" {
			fields[field] = code
			return
		}
	}
}

// Required rejects empty and whitespace-only text.
func Required(value string) string {
	if strings.TrimSpace(value) == "" {
		return "required"
	}
	return ""
}

// Text accepts UTF-8 strings without NUL, including empty strings.
// Combine it with Required for non-blank PostgreSQL text columns.
func Text(value string) string {
	if !utf8.ValidString(value) || strings.IndexByte(value, 0) >= 0 {
		return "invalid_text"
	}
	return ""
}

// Email accepts a single bare mailbox address without a display name.
func Email(value string) string {
	addr, err := mail.ParseAddress(value)
	if err != nil || addr.Address != value {
		return "invalid_email"
	}
	return ""
}

// MinLength counts Unicode code points, including whitespace.
func MinLength(n int) Rule[string] {
	return func(value string) string {
		if utf8.RuneCountInString(value) < n {
			return "too_short"
		}
		return ""
	}
}

// MaxLength counts Unicode code points, including whitespace.
func MaxLength(n int) Rule[string] {
	return func(value string) string {
		if utf8.RuneCountInString(value) > n {
			return "too_long"
		}
		return ""
	}
}

// Min requires a value greater than or equal to bound.
func Min[T cmp.Ordered](bound T) Rule[T] {
	return func(value T) string {
		if value >= bound {
			return ""
		}
		return "too_small"
	}
}

// Max requires a value less than or equal to bound.
func Max[T cmp.Ordered](bound T) Rule[T] {
	return func(value T) string {
		if value <= bound {
			return ""
		}
		return "too_large"
	}
}

// OneOf captures the allowed values when the rule is created.
func OneOf[T comparable](values ...T) Rule[T] {
	allowed := slices.Clone(values)
	return func(value T) string {
		if !slices.Contains(allowed, value) {
			return "invalid_choice"
		}
		return ""
	}
}
