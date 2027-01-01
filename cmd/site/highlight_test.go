package main

import (
	"html"
	"regexp"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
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
	h := routes(t.Context(), new(web.Routes))
	for path, want := range map[string]int{"/go": 4, "/rust": 3, "/examples/settlement": 0, "/examples": 4, "/docs": 6, "/cli": 0} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		body := w.Body.String()
		if got := strings.Count(body, `<code class="syntax">`); got != want {
			t.Errorf("%s: got %d highlighted snippets, want %d", path, got, want)
		}
		if path == "/docs" {
			for _, part := range []string{
				`<span class="kw">return</span>`, `<span class="fn">JSON</span>`,
				`<span class="type">Input</span>`, `<span class="fn">HTML</span>`,
				`<span class="fn">PreRender</span>`, `{{.URL}}`, `{{.Name}}`, `<span class="str">"/version"</span>`,
				`<pre><code>go build -o bin/shnrq ./cmd/shnrq`, `<pre><code>shnrq resource`, `<pre><code>shnrq notification report_ready`, `<section id="storage">`, `<section id="cache">`,
				`<section id="ratelimit">`, `href="/docs#ratelimit"`,
				`<section id="observe">`, `href="/docs#observe"`,
				`<section id="cluster">`, `href="/docs#cluster"`, `/readyz`,
				`<section id="distributed">`, `href="/docs#distributed"`,
				`<section id="security">`, `href="/docs#security"`,
				`<section id="production">`, `href="/docs#production"`, `bin/server -check`,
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
		text := tags.ReplaceAllString(string(highlightSnippet(src)), "")
		if strings.ContainsAny(text, "<>") || html.UnescapeString(text) != strings.TrimSuffix(src, "\n") {
			t.Fatalf("unexpected source text: %q", text)
		}
	}
}
