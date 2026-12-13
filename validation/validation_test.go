package validation_test

import (
	"maps"
	"math"
	"testing"

	"shanraq.com/validation"
)

func TestCheck(t *testing.T) {
	fields := map[string]string{}
	never := func(string) string { t.Fatal("ran after failure"); return "" }
	validation.Check(fields, "name", " \t\u2003", validation.Required, never)
	validation.Check(fields, "name", "test", never)
	validation.Check(fields, "price", int64(-1), validation.Min[int64](0))
	validation.Check(fields, "units", 5, validation.Min(5), validation.Max(5))
	validation.Check(fields, "terms", false, func(accepted bool) string {
		if !accepted {
			return "accept_terms"
		}
		return ""
	})
	want := map[string]string{"name": "required", "price": "too_small", "terms": "accept_terms"}
	if !maps.Equal(fields, want) {
		t.Fatalf("got %v, want %v", fields, want)
	}
}

func TestRules(t *testing.T) {
	allowed := []string{"draft", "published"}
	choice := validation.OneOf(allowed...)
	allowed[0] = "changed"
	for _, tc := range []struct{ got, want string }{
		{validation.Required("  A "), ""},
		{validation.Text("Шай"), ""},
		{validation.Text(""), ""},
		{validation.Text("a\x00b"), "invalid_text"},
		{validation.Text("\xff"), "invalid_text"},
		{validation.MinLength(3)("Шай"), ""},
		{validation.MaxLength(3)("Шай"), ""},
		{validation.MinLength(4)("Шай"), "too_short"},
		{validation.MaxLength(2)("Шай"), "too_long"},
		{validation.Email("a+b@example.com"), ""},
		{validation.Email("A <a@example.com>"), "invalid_email"},
		{validation.Email("a@"), "invalid_email"},
		{validation.Max(4)(5), "too_large"},
		{validation.Min(0.0)(math.NaN()), "too_small"},
		{choice("draft"), ""},
		{choice("changed"), "invalid_choice"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}
