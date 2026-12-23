package observe

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"shanraq.com/jethttp"
	"shanraq.com/jethttp/web"
)

func TestNativeAndWebsiteMetrics(t *testing.T) {
	m := New(Options{})
	next := m.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
		if m.Snapshot().InFlight != 1 {
			t.Error("action not counted")
		}
		return jethttp.JSON(201, 1)
	})
	out := next(t.Context(), jethttp.Input{})
	r := web.RequestForTest(t.Context(), "GET", &url.URL{Path: "/"}, nil)
	w := web.NewResponse("test")
	m.Measure(func(w *web.Response, r *web.Request) { web.Error(w, "missing", 404) })(w, r)
	func() {
		defer func() {
			if recover() != "test panic" {
				t.Error("panic lost")
			}
		}()
		m.Measure(func(*web.Response, *web.Request) { panic("test panic") })(web.NewResponse("test"), r)
	}()
	s := m.Snapshot()
	if s.Requests != 3 || s.InFlight != 0 || s.Panics != 1 || s.Status[2] != 1 || s.Status[4] != 1 || s.Status[5] != 1 || s.Bytes != uint64(len(out.Body)+w.Body.Len()) {
		t.Fatal(s)
	}
	scrape := web.NewResponse("test")
	m.Metrics(scrape, r)
	if !strings.Contains(scrape.Body.String(), `shanraq_http_requests_total{class="5xx"} 1`) {
		t.Fatal("missing error count")
	}
}
