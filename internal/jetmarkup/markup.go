// Package jetmarkup defines the markup rules shared by the CLI and renderer.
package jetmarkup

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var Field = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,62}$`)

// Scan checks every complete token. The compiler checks balance independently
// in each branch. Prevalidated literal fragments may start with closing tags.
func Scan(literal string, stack []string, fragment bool) ([]string, error) {
	if !utf8.ValidString(literal) || strings.ContainsRune(literal, 0) {
		return nil, errors.New("jettmpl: invalid literal")
	}
	for s := literal; ; {
		_, tag, ok := strings.Cut(s, "<")
		if !ok {
			break
		}
		name, next, ok := strings.Cut(tag, ">")
		if !ok {
			return nil, errors.New("jettmpl: incomplete tag or field in tag")
		}
		s = next
		name, closing := strings.CutPrefix(name, "/")
		if !TextElement(name) {
			return nil, errors.New("jettmpl: expected a plain text element without attributes")
		}
		if fragment {
			continue
		}
		if closing {
			if len(stack) == 0 || stack[len(stack)-1] != name {
				return nil, fmt.Errorf("jettmpl: unexpected closing tag %s", name)
			}
			stack = stack[:len(stack)-1]
		} else {
			stack = append(stack, name)
		}
	}
	return stack, nil
}

// TextElement reports whether the element accepts plain text slots.
func TextElement(name string) bool {
	switch name {
	case "main", "article", "section", "header", "footer", "div", "h1", "h2", "h3", "h4", "h5", "h6", "p", "strong", "em", "span", "ul", "ol", "li", "code", "pre":
		return true
	}
	return false
}
