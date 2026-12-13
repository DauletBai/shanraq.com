package kz

import (
	"math"
	"net/http/httptest"
	"testing"
)

func TestLanguage(t *testing.T) {
	for _, tc := range []struct{ query, header, want string }{
		{"", "ru-RU, en;q=0.8", "ru"},
		{"?lang=KK-kz", "ru", "kk"},
		{"?lang=de", "de, ru;q=0.1, en-US;q=0.9", "en"},
		{"", "en;q=0, ru;q=wrong, kk;q=1.1", "kk"},
		{"", "fr", "kk"},
	} {
		r := httptest.NewRequest("GET", "/"+tc.query, nil)
		r.Header.Set("Accept-Language", tc.header)
		w := httptest.NewRecorder()
		if got := Localize(w, r); got != tc.want || w.Header().Get("Content-Language") != tc.want || w.Header().Get("Vary") != "Accept-Language" {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}
func TestTenge(t *testing.T) {
	for amount, want := range map[int64]string{0: "0 ₸", 1: "0,01 ₸", -5: "-0,05 ₸", 100: "1 ₸", 123450: "1 234,50 ₸", math.MinInt64: "-92 233 720 368 547 758,08 ₸"} {
		if got := Tenge(amount); got != want {
			t.Errorf("%d: %q != %q", amount, got, want)
		}
	}
}

func TestValidationCatalogs(t *testing.T) {
	fields := map[string]string{"name": "required", "custom": "application_code"}
	for _, lang := range []string{"en", "kk", "ru"} {
		for _, code := range []string{"required", "invalid_text", "invalid_email", "too_short", "too_long", "too_small", "too_large", "invalid_choice", ""} {
			if validationText[lang][code] == "" {
				t.Errorf("missing %s translation for %q", lang, code)
			}
		}
		r := httptest.NewRequest("GET", "/?lang="+lang, nil)
		got, messages := ValidationMessages(r, fields)
		if got != lang || messages["custom"] != validationText[lang][""] || messages["name"] != validationText[lang]["required"] {
			t.Fatalf("language %q, messages %v", got, messages)
		}
	}
	if fields["name"] != "required" || fields["custom"] != "application_code" {
		t.Fatal("translated the original map")
	}
}
