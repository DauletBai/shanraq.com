package main

import (
	"go/scanner"
	"go/token"
	"strings"
)

type fragment struct {
	Class, Text string
}

// Split source into lines for the editor gutter. Keep the original whitespace
// and let html/template escape every fragment, including strings and comments.
func highlightGo(source string) [][]fragment {
	lines := [][]fragment{{}}
	appendText := func(class, text string) {
		for {
			part, rest, newline := strings.Cut(text, "\n")
			if part != "" {
				last := len(lines) - 1
				lines[last] = append(lines[last], fragment{class, part})
			}
			if !newline {
				return
			}
			lines = append(lines, nil)
			text = rest
		}
	}

	file := token.NewFileSet().AddFile("snippet.go", -1, len(source))
	var scan scanner.Scanner
	scan.Init(file, []byte(source), func(token.Position, string) {}, scanner.ScanComments)
	cursor := 0
	for {
		pos, tok, literal := scan.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && literal == "\n" {
			continue // Ignore semicolons inserted by the scanner.
		}
		if literal == "" {
			literal = tok.String()
		}
		start := file.Offset(pos)
		end := start + len(literal)
		class := tokenClass(tok, literal, source[:start], source[end:])
		if class != "" {
			appendText("", source[cursor:start])
			appendText(class, source[start:end])
			cursor = end
		}
	}
	appendText("", source[cursor:])
	return lines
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
