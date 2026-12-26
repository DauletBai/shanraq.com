package source

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"text/template/parse"
)

var builtins = map[string]any{"eq": true, "ne": true, "lt": true, "gt": true, "ge": true, "le": true, "or": true, "and": true, "not": true, "index": true, "len": true, "printf": true}

type execution struct {
	*Template
	literal func(string) error
	value   func(any) error
	vars    []binding
	depth   int
}
type binding struct {
	name  string
	value any
}

// Walk keeps trusted literals separate from interpolations for the layout renderer.
func (t *Template) Walk(name string, data any, literal func(string) error, value func(any) error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			if failure, ok := p.(executionError); ok {
				err = fmt.Errorf("jettmpl: %s: %w", name, failure.err)
				return
			}
			err = fmt.Errorf("jettmpl: invalid expression in %s", name)
		}
	}()
	e := execution{Template: t, literal: literal, value: value}
	e.include(name, data)
	return nil
}

type executionError struct{ err error }

func check(err error) {
	if err != nil {
		panic(executionError{err})
	}
}

func (e *execution) include(name string, v any) {
	tr := e.trees[name]
	if tr == nil || e.depth >= 64 {
		panic("invalid include")
	}
	prev := e.vars
	e.vars = []binding{{"$", v}}
	e.depth++
	e.list(tr.Root, v)
	e.depth--
	e.vars = prev
}

func (e *execution) list(l *parse.ListNode, dot any) {
	if l == nil {
		return
	}
	base := len(e.vars)
	for _, n := range l.Nodes {
		mark := len(e.vars)
		switch n := n.(type) {
		case *parse.TextNode:
			check(e.literal(string(n.Text)))
		case *parse.ActionNode:
			v := e.pipe(n.Pipe, dot)
			if len(n.Pipe.Decl) == 0 {
				check(e.value(printable(v)))
			} else {
				continue
			}
		case *parse.TemplateNode:
			e.include(n.Name, e.pipe(n.Pipe, dot))
		case *parse.IfNode:
			if truth(e.pipe(n.Pipe, dot)) {
				e.list(n.List, dot)
			} else {
				e.list(n.ElseList, dot)
			}
		case *parse.WithNode:
			if v := e.pipe(n.Pipe, dot); truth(v) {
				e.list(n.List, v)
			} else {
				e.list(n.ElseList, dot)
			}
		case *parse.RangeNode:
			v := reflect.ValueOf(e.eval(n.Pipe, dot))
			if !v.IsValid() || v.Len() == 0 {
				e.list(n.ElseList, dot)
				break
			}
			item := func(k, x any) {
				for i, id := range n.Pipe.Decl {
					a := x
					if i == 0 && len(n.Pipe.Decl) == 2 {
						a = k
					}
					e.vars = append(e.vars, binding{id.Ident[0], a})
				}
				e.list(n.List, x)
				e.vars = e.vars[:mark]
			}
			switch v.Kind() {
			case reflect.Array, reflect.Slice:
				for i := 0; i < v.Len(); i++ {
					item(i, v.Index(i).Interface())
				}
			case reflect.Map:
				if v.Type().Key().Kind() != reflect.String {
					panic("expected string keys")
				}
				keys := v.MapKeys()
				slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
				for _, k := range keys {
					item(k.Interface(), v.MapIndex(k).Interface())
				}
			default:
				panic("invalid range")
			}
		default:
			panic("unsupported statement")
		}
		e.vars = e.vars[:mark]
	}
	e.vars = e.vars[:base]
}

// Resolve pointers only at output. Helpers and conditionals receive the
// original value so an optional zero is distinct from an absent field.
func printable(v any) any {
	for i := 0; i < 64; i++ {
		switch v.(type) {
		case fmt.Stringer, error:
			return v
		}
		x := reflect.ValueOf(v)
		if x.Kind() != reflect.Pointer {
			return v
		}
		if x.IsNil() {
			return nil
		}
		v = x.Elem().Interface()
	}
	panic("cyclic pointer")
}

func truth(v any) bool {
	x := reflect.ValueOf(v)
	switch x.Kind() {
	case reflect.Invalid:
		return false
	case reflect.Array, reflect.String, reflect.Map, reflect.Slice:
		return x.Len() != 0
	case reflect.Struct:
		return true
	default:
		return !x.IsZero()
	}
}

func (e *execution) pipe(p *parse.PipeNode, d any) any {
	if p == nil {
		return nil
	}
	v := e.eval(p, d)
	for _, id := range p.Decl {
		if p.IsAssign {
			e.vars[e.find(id.Ident[0])].value = v
		} else {
			e.vars = append(e.vars, binding{id.Ident[0], v})
		}
	}
	return v
}

func (e *execution) find(name string) int {
	for i := len(e.vars) - 1; i >= 0; i-- {
		if e.vars[i].name == name {
			return i
		}
	}
	panic("undefined variable")
}

func (e *execution) eval(p *parse.PipeNode, d any) any {
	var last any
	for j, c := range p.Cmds {
		arg := c.Args[0]
		id, _ := arg.(*parse.IdentifierNode)
		var a []any
		for _, x := range c.Args[1:] {
			v := e.atom(x, d, nil)
			a = append(a, v)
			if id != nil && (id.Ident == "or" && truth(v) || id.Ident == "and" && !truth(v)) {
				break
			}
		}
		if j > 0 {
			a = append(a, last)
		}
		last = e.atom(arg, d, a)
	}
	return last
}

func (e *execution) atom(n parse.Node, d any, a []any) any {
	switch x := n.(type) {
	case *parse.DotNode:
		return d
	case *parse.StringNode:
		return x.Text
	case *parse.BoolNode:
		return x.True
	case *parse.NilNode:
		return nil
	case *parse.NumberNode:
		if x.IsInt {
			return int(x.Int64)
		}
		return x.Float64
	case *parse.PipeNode:
		return e.pipe(x, d)
	case *parse.IdentifierNode:
		return e.call(x.Ident, a)
	case *parse.FieldNode:
		return field(d, x.Ident, a)
	case *parse.VariableNode:
		return field(e.vars[e.find(x.Ident[0])].value, x.Ident[1:], a)
	case *parse.ChainNode:
		return field(e.atom(x.Node, d, nil), x.Field, a)
	}
	panic("unknown expression")
}

func field(obj any, ids []string, a []any) any {
	for i, id := range ids {
		v := reflect.ValueOf(obj)
		if m := v.MethodByName(id); m.IsValid() {
			if i == len(ids)-1 {
				return invoke(m, a)
			}
			obj = invoke(m, nil)
			continue
		}
		v = reflect.Indirect(v)
		if v.Kind() == reflect.Map {
			obj = v.MapIndex(reflect.ValueOf(id)).Interface()
		} else {
			obj = v.FieldByName(id).Interface()
		}
	}
	if len(a) != 0 {
		panic("unexpected arguments")
	}
	return obj
}

func invoke(f reflect.Value, a []any) any {
	args := make([]reflect.Value, len(a))
	for i, x := range a {
		args[i] = reflect.ValueOf(x)
	}
	r := f.Call(args)
	if len(r) == 2 && !r[1].IsNil() {
		check(r[1].Interface().(error))
	}
	return r[0].Interface()
}

func (e *execution) call(id string, a []any) any {
	if fn, ok := e.funcs[id]; ok {
		return invoke(reflect.ValueOf(fn), a)
	}
	x := reflect.ValueOf(a[0])
	switch id {
	case "or", "and":
		return a[len(a)-1]
	case "not":
		return !truth(a[0])
	case "printf":
		return fmt.Sprintf(a[0].(string), a[1:]...)
	case "len":
		return x.Len()
	case "index":
		if x.Kind() == reflect.Map {
			return x.MapIndex(reflect.ValueOf(a[1])).Interface()
		}
		return x.Index(a[1].(int)).Interface()
	case "eq", "ne":
		for _, b := range a[1:] {
			if equal(a[0], b) {
				return id == "eq"
			}
		}
		return id == "ne"
	case "lt", "le", "gt", "ge":
		y := reflect.ValueOf(a[1])
		var cmp int
		if x.Kind() == reflect.String && y.Kind() == reflect.String {
			cmp = strings.Compare(x.String(), y.String())
		} else {
			cmp = compareInt(x, y)
		}
		return (id == "lt" && cmp < 0) || (id == "le" && cmp <= 0) || (id == "gt" && cmp > 0) || (id == "ge" && cmp >= 0)
	}
	panic("unknown helper")
}

func equal(a, b any) bool {
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	if x.Kind() == reflect.String && y.Kind() == reflect.String {
		return x.String() == y.String()
	}
	if (x.CanInt() || x.CanUint()) && (y.CanInt() || y.CanUint()) {
		return compareInt(x, y) == 0
	}
	return a == b
}

func compareInt(x, y reflect.Value) int {
	if x.CanInt() && x.Int() < 0 {
		if y.CanUint() || x.Int() < y.Int() {
			return -1
		}
		if x.Int() == y.Int() {
			return 0
		}
		return 1
	}
	if y.CanInt() && y.Int() < 0 {
		return 1
	}
	asUint := func(v reflect.Value) uint64 {
		if v.CanInt() {
			return uint64(v.Int())
		}
		return v.Uint()
	}
	if asUint(x) < asUint(y) {
		return -1
	}
	if asUint(x) > asUint(y) {
		return 1
	}
	return 0
}
