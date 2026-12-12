package reports

import (
	"net/http/httptest"
	"testing"
)

func TestUnauthenticated(t *testing.T) {
	w := httptest.NewRecorder()
	Routes(nil).ServeHTTP(w, httptest.NewRequest("POST", "/reports", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
