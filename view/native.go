package view

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	shnrq "shanraq.com"
	"shanraq.com/internal/jetmarkup"
	"shanraq.com/jettmpl"
)

// ParseNative compiles one trusted layout with its page and referenced partials.
// Names omit the directory prefix and .html suffix. No file is read at request time.
func ParseNative[T any](files fs.FS, layout, page string) (*jettmpl.HTML[T], error) {
	read := func(dir, name string) (string, error) {
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) {
			return "", fmt.Errorf("view: invalid %s name %q", dir, name)
		}
		return jetmarkup.ReadSource(files, dir+"/"+name+".html")
	}
	base, err := read("layouts", layout)
	if err != nil {
		return nil, err
	}
	content, err := read("pages", page)
	if err != nil {
		return nil, err
	}
	h, err := jettmpl.CompileLayout[T](base, content, files)
	if err != nil {
		return nil, fmt.Errorf("view: layout %q, page %q: %w", layout, page, err)
	}
	return h, nil
}

// NativeHandler loads request data for a script-free native page. The
// reply may borrow connection memory. Copy the body before retaining it.
func NativeHandler[T any](page *jettmpl.HTML[T], load func(context.Context, shnrq.Input) (T, error)) shnrq.Action {
	return func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		data, err := load(ctx, in)
		if err != nil {
			return shnrq.JSON(500, "page unavailable")
		}
		return page.ReplyFor(in, data)
	}
}
