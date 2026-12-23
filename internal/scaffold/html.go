package scaffold

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	syntax "text/template/parse"
	"unicode/utf8"

	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jetmarkup"
	"shanraq.com/jettmpl"
)

// HTML generates a typed page in the application main package.
func HTML(name string) error {
	src, err := readHTML(name)
	if err != nil {
		return err
	}
	typ := strings.ToUpper(name[:1]) + name[1:] + "Page"
	var next []byte
	if p, e := jettmpl.Compile(src); e == nil {
		fields := p.Fields()
		for _, key := range fields {
			if reservedPageMethod(key) {
				return fmt.Errorf("reserved field %s", key)
			}
		}
		next, err = render("html_gen.go", struct {
			Name, Type, Source string
			Fields             []string
		}{name, typ, src, fields})
	} else {
		next, err = generateBlocks(name, typ, src)
	}
	if err != nil {
		return fmt.Errorf("%s.html: %w", name, err)
	}
	return writeGenerated(name+"_html_gen.go", next, "html")
}

func reservedPageMethod(key string) bool {
	return key == "Reply" || key == "Live" || key == "ReplyInto" || key == "LiveInto"
}

func readHTML(name string) (string, error) {
	if len(name) > 63 || !identifier.MatchString(name) || strings.Contains(name, "_") {
		return "", errors.New("expected a lowercase page name with optional digits")
	}
	dir := filepath.Join("views", "native")
	path := filepath.Join(dir, name+".html")
	for _, d := range []string{"views", dir} {
		info, err := os.Lstat(d)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("expected directory %s", d)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular file %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, jethttp.MaxBody+1))
	if err != nil {
		return "", err
	}
	if len(data) > jethttp.MaxBody || !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
		return "", fmt.Errorf("invalid template size or encoding in %s", path)
	}
	return string(data), nil
}

type pageShape struct {
	Name, Key string
	Fields    map[string]string
	Hint      int
}

type htmlGenerator struct {
	Name                string
	Shapes              []*pageShape
	Literals            []string
	Bindings            map[string]bool
	Code, Hint          string
	trees               map[string]*syntax.ListNode
	code                strings.Builder
	nodes, slots, total int
}

// Only lower a small subset of the Go template syntax. No user expression
// is ever emitted as Go code. Each branch must close its own tags.
func generateBlocks(name, typ, src string) ([]byte, error) {
	root, err := template.New(name).Parse(src)
	if err != nil {
		return nil, err
	}
	shape := &pageShape{Name: typ, Fields: map[string]string{}}
	g := htmlGenerator{Name: name, Bindings: make(map[string]bool), Shapes: []*pageShape{shape}, trees: map[string]*syntax.ListNode{}, total: len(src)}
	for _, t := range root.Templates() {
		g.trees[t.Name()] = t.Tree.Root
	}
	if err = g.emit(root.Tree.Root, shape, 0); err != nil {
		return nil, err
	}
	if g.slots == 0 {
		return nil, errors.New("expected at least one field")
	}
	g.Code = g.code.String()
	g.Hint = fmt.Sprint(shape.Hint)
	for _, item := range g.Shapes[1:] {
		g.Hint += fmt.Sprintf("+len(p.%s)*%d", item.Key, item.Hint)
	}
	return render("blocks_gen.go", &g)
}

func (g *htmlGenerator) include(name string) (*syntax.ListNode, error) {
	if tree := g.trees[name]; tree != nil {
		return tree, nil
	}
	src, err := readHTML(name)
	if err != nil {
		return nil, err
	}
	g.total += len(src)
	if g.total > jethttp.MaxBody {
		return nil, errors.New("combined sources exceed 64 KiB")
	}
	t, err := template.New(name).Parse(src)
	if err != nil {
		return nil, err
	}
	if len(t.Templates()) != 1 {
		return nil, errors.New("put definitions in the entry page")
	}
	g.trees[name] = t.Tree.Root
	return t.Tree.Root, nil
}

func argument(pipe *syntax.PipeNode) syntax.Node {
	if pipe == nil || len(pipe.Decl) != 0 || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) != 1 {
		return nil
	}
	return pipe.Cmds[0].Args[0]
}

func (g *htmlGenerator) emit(list *syntax.ListNode, shape *pageShape, depth int) error {
	if depth > 16 {
		return errors.New("recursive or deeply nested template")
	}
	var stack []string
	for _, n := range list.Nodes {
		g.nodes++
		if g.nodes > 512 {
			return errors.New("too many expanded template nodes")
		}
		var pipe *syntax.PipeNode
		kind := "string"
		switch node := n.(type) {
		case *syntax.TextNode:
			text := string(node.Text)
			if strings.Contains(text, "}}") {
				return errors.New("unexpected closing delimiter")
			}
			var err error
			stack, err = jetmarkup.Scan(text, stack, false)
			if err != nil {
				return err
			}
			shape.Hint += len(text)
			if shape.Hint > jethttp.MaxBody {
				return errors.New("expanded template too large")
			}
			fmt.Fprintf(&g.code, "b.Static(%sLiteral%d)\n", g.Name, len(g.Literals))
			g.Literals = append(g.Literals, text)
			continue
		case *syntax.TemplateNode:
			if _, ok := argument(node.Pipe).(*syntax.DotNode); !ok {
				return errors.New("components require the current value (.)")
			}
			tree, err := g.include(node.Name)
			if err != nil {
				return err
			}
			if err = g.emit(tree, shape, depth+1); err != nil {
				return err
			}
			continue
		case *syntax.ActionNode:
			pipe = node.Pipe
		case *syntax.IfNode:
			pipe = node.Pipe
			kind = "bool"
		case *syntax.RangeNode:
			if shape != g.Shapes[0] || node.ElseList != nil {
				return errors.New("nested lists and range else are unsupported")
			}
			pipe = node.Pipe
			kind = "list"
		default:
			return fmt.Errorf("unsupported template node %T", node)
		}
		f, ok := argument(pipe).(*syntax.FieldNode)
		if !ok || len(f.Ident) != 1 || !jetmarkup.Field.MatchString(f.Ident[0]) {
			return errors.New("expected a single exported field")
		}
		key := f.Ident[0]
		g.slots++
		if g.slots > 64 {
			return errors.New("more than 64 field references")
		}
		if reservedPageMethod(key) {
			return fmt.Errorf("reserved field %s", key)
		}
		if old := shape.Fields[key]; old != "" && old != kind {
			return fmt.Errorf("conflicting or repeated list field %s", key)
		}
		shape.Fields[key] = kind
		switch node := n.(type) {
		case *syntax.ActionNode:
			shape.Hint += 16
			g.Bindings[key] = true
			fmt.Fprintf(&g.code, "b.BoundText(%sBinding%s,p.%s)\n", g.Name, key, key)
		case *syntax.IfNode:
			for i, branch := range []*syntax.ListNode{node.List, node.ElseList} {
				if branch == nil {
					continue
				}
				fmt.Fprintf(&g.code, "if b.Branch(%q,p.%s,%t){\n", key, key, i == 0)
				if err := g.emit(branch, shape, depth+1); err != nil {
					return err
				}
				g.code.WriteString("b.EndBranch()\n}\n")
			}
		case *syntax.RangeNode:
			item := &pageShape{Key: key, Name: shape.Name + key + "Item", Fields: map[string]string{}}
			shape.Fields[key] = "[]" + item.Name
			g.Shapes = append(g.Shapes, item)
			fmt.Fprintf(&g.code, "jettmpl.Rows(&b,%q,p.%s,func(p %s){\n", key, key, item.Name)
			if err := g.emit(node.List, item, depth+1); err != nil {
				return err
			}
			g.code.WriteString("})\n")
		}
	}
	if len(stack) != 0 {
		return fmt.Errorf("unclosed <%s> in template block", stack[len(stack)-1])
	}
	return nil
}
