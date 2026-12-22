package main

import (
	"html"
	"html/template"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/config"
)

func TestGoSourceText(t *testing.T) {
	view := template.Must(template.New("test").Funcs(template.FuncMap{"highlightGo": highlightGo}).ParseFS(site, "templates/syntax.html"))
	tags := regexp.MustCompile(`<code class="syntax">|</code>|<span class="(source-line|comment|str|value|type|fn|name|kw)">|</span>`)
	for _, source := range []string{
		samples[0].Code, samples[1].Code, samples[2].Code, samples[3].Code,
		"// <script> & escaped text\n\tname := `first\nsecond`\n\n/* one\ntwo */",
		"if n < 42 { return \"Сәлем, \\\"Go\\\"\" }\n",
		"/* </span>\r\n<img src=x onerror=alert(1)> */\r\ns := `<&\r\n>\r\n`; f(s)",
		"</code><script>alert('unsafe')</script>\n// &lt; \" '",
		"\xff", "",
	} {
		var out strings.Builder
		if err := view.ExecuteTemplate(&out, "go", source); err != nil {
			t.Fatal(err)
		}
		text := tags.ReplaceAllString(out.String(), "")
		if strings.ContainsAny(text, "<>") {
			t.Fatalf("unexpected markup in %q", out.String())
		}
		got := html.UnescapeString(text)
		if got != source {
			t.Errorf("rendered %q, want %q", got, source)
		}
	}
}

func TestSyntaxHighlighting(t *testing.T) {
	h := shanraq.Handler(config.HTTP{}, routes(t.Context(), new(shanraq.Mux)))
	for path, want := range map[string]int{"/go": 4, "/rust": 3, "/examples/settlement": 0, "/examples": 4, "/docs": 15, "/cli": 0} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		body := w.Body.String()
		if got := strings.Count(body, `<code class="syntax">`); got != want {
			t.Errorf("%s: got %d highlighted snippets, want %d", path, got, want)
		}
		if path == "/docs" {
			for _, part := range []string{
				`<span class="kw">return</span>`, `<span class="fn">Handle</span>`,
				`<span class="type">Request</span>`, `<span class="value">nil</span>`,
				`<span class="str">"GET /version"</span>`,
				`<pre><code>go install shanraq.com/cmd/shnrq@v0.1.0-rc.4`, `<pre><code>shnrq resource`, `<pre><code>shnrq notification report_ready`, `<section id="storage">`, `<section id="cache">`,
				`<section id="ratelimit">`, `href="/docs#ratelimit"`,
				`<section id="observe">`, `href="/docs#observe"`,
				`<section id="cluster">`, `href="/docs#cluster"`, `<span class="fn">StartClusterExport</span>`,
				`<section id="distributed">`, `href="/docs#distributed"`,
				`<section id="security">`, `href="/docs#security"`,
				`<section id="production">`, `href="/docs#production"`, `bin/server -check`,
				`<section id="http-engine">`, `href="/docs#http-engine"`, `readhttp.Server`, `readhttp.NewMixed`,
				`http.ReadRequest`, `readhttp.NewPublic`, `HTTP_PUBLIC_NATIVE=1`, `href="/benchmarks#docker"`, `HTTP_NATIVE=0`, `fasthttp.Server`,
				`<section id="performance">`, `href="/docs#performance"`,
			} {
				if !strings.Contains(html.UnescapeString(body), part) {
					t.Errorf("missing %s", part)
				}
			}
		}
	}
}

func TestRustSourceText(t *testing.T) {
	tags := regexp.MustCompile(`<span class="(source-line|comment|str|value|type|fn|name|kw)">|</span>`)
	for _, src := range []string{amountsCode, idsCode, checksCode, `let s = "</code><script>"; // <&> `} {
		text := tags.ReplaceAllString(string(highlightRust(src)), "")
		if strings.ContainsAny(text, "<>") || html.UnescapeString(text) != strings.TrimSuffix(src, "\n") {
			t.Fatalf("unexpected source text: %q", text)
		}
	}
}
