package respond

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type customString string

func (customString) MarshalJSON() ([]byte, error) { return []byte(`"custom"`), nil }

func TestStringResponse(t *testing.T) {
	write := JSONWriter[string](http.StatusCreated)
	for _, text := range []string{
		"", "plain", "line\n\t\"\\\x00", "Сәлем 🌐 <&>\u2028", "\xff",
		strings.Repeat("x", maxBufferCap-2), strings.Repeat("x", maxBufferCap-1),
		strings.Repeat("\x00", maxBufferCap/2), strings.Repeat("x", maxBufferCap) + "\xff", "small again",
	} {
		w := httptest.NewRecorder()
		want, wantErr := json.Marshal(&text)
		err := write(w, text)
		if wantErr != nil {
			if err == nil || err.Error() != wantErr.Error() || len(w.Header()) != 0 || w.Body.Len() != 0 || w.Code != 200 {
				t.Fatalf("invalid input committed a response or changed error: %v", err)
			}
			continue
		}
		if err != nil || w.Code != http.StatusCreated || w.Body.String() != string(want) ||
			w.Header().Get("Content-Type") != "application/json" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("incorrect JSON response for %d input bytes: %v", len(text), err)
		}
	}
	w := httptest.NewRecorder()
	if err := JSONWriter[customString](200)(w, "original"); err != nil || w.Body.String() != `"custom"` {
		t.Fatalf("lost custom marshaler: %v", err)
	}
	w = httptest.NewRecorder()
	if err := JSONWriter[string](204)(w, "\xff"); err != nil || w.Code != 204 || w.Body.Len() != 0 {
		t.Fatalf("unexpected 204 response: %v", err)
	}
}
