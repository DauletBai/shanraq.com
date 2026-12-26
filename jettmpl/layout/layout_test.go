package layout

import (
	"strings"
	"testing"
)

func TestLayoutContexts(t *testing.T) {
	for _, tc := range []struct {
		src   string
		value any
		want  string
	}{
		{`<p>{{.}}</p>`, "<a>\x00", `<p>&lt;a&gt;�</p>`},
		{`<p title="{{.}}">{{.}}</p>`, HTML("<b>x</b>"), `<p title="&lt;b&gt;x&lt;/b&gt;"><b>x</b></p>`},
		{`<a href="{{.}}">link</a>`, "java\tscript:void(0)", `<a href="#ZgotmplZ">link</a>`},
		{`<a href="java{{.}}">link</a>`, "script:alert(1)", `<a href="#ZgotmplZ">link</a>`},
		{`<script type="application/ld+json">{{.}}</script>`, "</script>", `<script type="application/ld+json">"\u003c/script\u003e"</script>`},
		{`<textarea>{{.}}</textarea>`, HTML("</textarea>"), `<textarea>&lt;/textarea&gt;</textarea>`},
	} {
		var out strings.Builder
		if err := Must(New("test").Parse(tc.src)).Execute(&out, tc.value); err != nil || out.String() != tc.want {
			t.Errorf("%s: %q (%v)", tc.src, out.String(), err)
		}
	}
}

func TestRejectUnsupportedContextsBeforeWrite(t *testing.T) {
	for _, src := range []string{`<script>{{.}}</script>`, `<style>{{.}}</style>`, `<a onclick="{{.}}">`, `<a {{.}}="x">`, `<img src={{.}}>`, `<!-- {{.}} -->`, `<{{.}}>`, `<script src="{{.}}"></script>`, `<meta http-equiv="refresh" content="{{.}}">`, `<input value="{{.Missing}}">`} {
		var out strings.Builder
		if err := Must(New("test").Parse("prefix"+src)).Execute(&out, "x"); err == nil || out.Len() != 0 {
			t.Errorf("accepted %q: %s", src, out.String())
		}
	}
}
