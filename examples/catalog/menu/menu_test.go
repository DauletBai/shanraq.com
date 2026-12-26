package menu

import (
	"regexp"
	"strings"
	"testing"

	"shanraq.com/kz"
)

func TestMenu(t *testing.T) {
	for _, path := range []string{"/examples/catalog", "/"} {
		data := menu{"KZT & USD", "Tea</title>", []item{{"<tea>", 120000}}}
		out, err := render(path, data)
		if err != nil {
			t.Fatal(err)
		}
		s := compactMenu(out)
		for _, want := range []string{"Tea&lt;/title&gt;", "KZT &amp; USD", "<li><span>&lt;tea&gt;</span><strong>" + kz.Tenge(120000) + "</strong></li>", "data-toggle-theme"} {
			if !strings.Contains(s, want) {
				t.Errorf("missing %q", want)
			}
		}
		for _, meta := range []string{`rel="canonical"`, `application/ld+json`} {
			if strings.Contains(s, meta) != (path == "/examples/catalog") {
				t.Error(path, meta)
			}
		}
	}
	out, err := render("/", menu{})
	if err != nil || !strings.Contains(compactMenu(out), "<ul><li>No teas available</li></ul>") {
		t.Fatal(err)
	}
}

// Ignore layout whitespace between tags, preserving the spaces in prices.
func compactMenu(page []byte) string {
	return regexp.MustCompile(`>\s+<`).ReplaceAllString(string(page), "><")
}
