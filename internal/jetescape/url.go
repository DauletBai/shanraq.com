// Package jetescape shares the link policy across Jet Templates.
package jetescape

import "strings"

var textEscape = [256]string{
	0:    "\uFFFD",
	'"':  "&#34;",
	'&':  "&amp;",
	'\'': "&#39;",
	'+':  "&#43;",
	'<':  "&lt;",
	'>':  "&gt;",
}

// A link is the entire quoted attribute, never a URL suffix or query component.
// Do not accept network-path references, backslashes or hidden control bytes.
func Allowed(s string) bool {
	if strings.TrimSpace(s) != s || strings.HasPrefix(s, "//") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] == 127 || s[i] == '\\' {
			return false
		}
	}
	// A leading slash already precedes any possible scheme delimiter.
	if strings.HasPrefix(s, "/") {
		return true
	}
	scheme, rest, found := strings.Cut(s, ":")
	if !found || strings.Contains(scheme, "/") {
		return true
	}
	if strings.EqualFold(scheme, "mailto") {
		return rest != ""
	}
	if !strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http") {
		return false
	}
	host, ok := strings.CutPrefix(rest, "//")
	return ok && host != "" && !strings.ContainsAny(host[:1], "/?# ")
}

// Preserve URL separators, then HTML-escape the quoted attribute. A percent
// is preserved only as the first byte of an existing percent escape.
var linkEscape = func() [256]string {
	const hex = "0123456789abcdef"
	var table [256]string
	for i := range table {
		if strings.IndexByte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-._~!#$&*+,/:;=?@[]", byte(i)) >= 0 {
			table[i] = textEscape[i]
		} else {
			table[i] = string([]byte{'%', hex[i>>4], hex[i&15]})
		}
	}
	return table
}()

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func percentEncoded(s string, i int) bool {
	return s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2])
}

func Length(s string) int {
	n := len(s)
	for i := 0; i < len(s); i++ {
		if r := linkEscape[s[i]]; r != "" && !percentEncoded(s, i) {
			n += len(r) - 1
		}
	}
	return n
}

func Append(out []byte, s string) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		if r := linkEscape[s[i]]; r != "" && !percentEncoded(s, i) {
			out = append(out, s[start:i]...)
			out = append(out, r...)
			start = i + 1
		}
	}
	return append(out, s[start:]...)
}

func Growth(c byte) int { return len(linkEscape[c]) - 1 }
