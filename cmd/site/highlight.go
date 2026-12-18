package main

import (
	"go/scanner"
	"go/token"
	"html/template"
	"regexp"
	"strings"
)

// Both tokenizers emit fixed CSS class names. Escape all source text,
// including whitespace between tokens, before returning the HTML fragment.
func highlightSource(source string, scanTokens func(string, func(string, string))) template.HTML {
	const line = `<span class="source-line">`
	var out strings.Builder
	out.Grow(len(source) + len(line))
	out.WriteString(line)
	appendText := func(class, text string) {
		for {
			part, rest, newline := strings.Cut(text, "\n")
			if part != "" {
				if class != "" {
					out.WriteString(`<span class="`)
					out.WriteString(class)
					out.WriteString(`">`)
				}
				out.WriteString(template.HTMLEscapeString(part))
				if class != "" {
					out.WriteString("</span>")
				}
			}
			if !newline {
				return
			}
			out.WriteString("</span>\n" + line)
			text = rest
		}
	}

	scanTokens(source, appendText)
	out.WriteString("</span>")
	return template.HTML(out.String())
}

func highlightGo(source string) template.HTML {
	return highlightSource(source, func(source string, appendText func(string, string)) {
		file := token.NewFileSet().AddFile("snippet.go", -1, len(source))
		var scan scanner.Scanner
		scan.Init(file, []byte(source), func(token.Position, string) {}, scanner.ScanComments)
		cursor := 0
		for {
			pos, tok, _ := scan.Scan()
			if tok == token.EOF {
				break
			}
			if tok == token.SEMICOLON {
				continue // Preserve explicit semicolons in the unstyled text.
			}
			// Scanner literals may omit carriage returns in comments and raw strings.
			start, end := file.Offset(pos), file.Offset(scan.End())
			class := tokenClass(tok, source[start:end], source[:start], source[end:])
			if class != "" {
				appendText("", source[cursor:start])
				appendText(class, source[start:end])
				cursor = end
			}
		}
		appendText("", source[cursor:])
	})
}

// The Rust snippets use simple identifiers, decimal literals and quoted strings.
var rustToken = regexp.MustCompile(`//[^\n]*|"(?:\\.|[^"\\])*"|[A-Za-z_][A-Za-z0-9_]*|[0-9][0-9_]*`)

func highlightRust(source string) template.HTML {
	return highlightSource(strings.TrimSuffix(source, "\n"), func(source string, appendText func(string, string)) {
		cursor := 0
		for _, loc := range rustToken.FindAllStringIndex(source, -1) {
			start, end := loc[0], loc[1]
			word := source[start:end]
			class := "name"
			switch {
			case word == "use" || word == "let" || word == "fn":
				class = "kw"
			case word[0] == '"':
				class = "str"
			case word[0] == '/':
				class = "comment"
			case word[0] >= '0' && word[0] <= '9':
				class = "value"
			case strings.HasPrefix(source[end:], "(") || strings.HasPrefix(source[end:], "!"):
				class = "fn"
			case token.IsExported(word):
				class = "type"
			}
			appendText("", source[cursor:start])
			appendText(class, word)
			cursor = end
		}
		appendText("", source[cursor:])
	})
}

// Snippets may be incomplete statements, so use local context for names.
func tokenClass(tok token.Token, text, before, after string) string {
	switch tok {
	case token.COMMENT:
		return "comment"
	case token.STRING, token.CHAR:
		return "str"
	case token.INT, token.FLOAT, token.IMAG:
		return "value"
	case token.IDENT:
		switch text {
		case "nil", "true", "false", "iota":
			return "value"
		case "any", "bool", "byte", "comparable", "error", "rune", "string",
			"int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
			"float32", "float64", "complex64", "complex128":
			return "type"
		}
		next := strings.TrimLeft(after, " \t")
		switch {
		case strings.HasPrefix(next, "("):
			return "fn"
		case strings.HasSuffix(before, "http.") && strings.HasPrefix(text, "Status"):
			return "value"
		case strings.HasPrefix(next, ":"), strings.HasPrefix(next, "."):
			return "name"
		case token.IsExported(text):
			return "type"
		}
		return "name"
	}
	if tok.IsKeyword() || tok == token.DEFINE || tok == token.ASSIGN {
		return "kw"
	}
	return ""
}
