package jettmpl_test

import (
	"bytes"
	"strings"
	"testing"

	"shanraq.com/jettmpl"
)

func TestBuilderBoundary(t *testing.T) {
	const limit = 64 << 10
	for _, v := range []string{strings.Repeat("a", limit), strings.Repeat("&", limit/5) + "a"} {
		b := jettmpl.NewBuilder(false, 0)
		b.Text("Field", v)
		r := b.Finish()
		if r.Status != 200 || len(r.Body) != limit || b.Finish().Status != 500 {
			t.Fatal("ownership or length")
		}
		b = jettmpl.NewBuilder(false, 4)
		b.Text("Field", v+"!")
		if b.Finish().Status != 500 {
			t.Fatal("oversized render")
		}
	}
}

func TestBuilderPrototype(t *testing.T) {
	type row struct {
		Visible bool
		Private string
	}
	b := jettmpl.NewBuilder(true, 32)
	jettmpl.List(b, "Items", []row{{false, "must stay hidden"}}, func(b *jettmpl.Builder, p row) {
		if b.Branch("Visible", p.Visible, true) {
			b.Text("Private", p.Private)
			b.EndBranch()
		}
	})
	r := b.Finish()
	if r.Status != 200 || bytes.Contains(r.Body, []byte("must stay hidden")) || !bytes.Contains(r.Body, []byte(`<span data-jet="Private"></span>`)) {
		t.Fatal(string(r.Body))
	}
	b = jettmpl.NewBuilder(true, 0)
	b.Text(`Field" bad="1`, "test")
	if b.Finish().Status != 500 {
		t.Fatal("accepted invalid binding")
	}
}

func TestLiteralCheck(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("allowed script")
		}
	}()
	jettmpl.MustLiteral("<script>")
}

func TestBinding(t *testing.T) {
	field := jettmpl.MustBinding("Title")
	for _, live := range []bool{true, false} {
		const input = "<& 'Қазақстан' + чай 🍵 & >"
		generated := jettmpl.BuildInto(nil, live, 0)
		generated.BoundText(field, input)
		manual := jettmpl.NewBuilder(live, 0)
		manual.Text("Title", input)
		got, want := generated.Finish(), manual.Finish()
		if got.Status != 200 || !bytes.Equal(got.Body, want.Body) {
			t.Fatal("binding changed page", string(got.Body))
		}
		for _, invalid := range []string{"a&\x80", "<\xc0\xaf", "қ>\xe2\x82", "\xFF", "茶\xed\xa0\x80"} {
			b := jettmpl.BuildInto(make([]byte, 4096), live, 0)
			b.BoundText(field, "private")
			b.BoundText(field, invalid)
			if r := b.Finish(); r.Status != 500 || bytes.Contains(r.Body, []byte("private")) {
				t.Fatalf("accepted invalid UTF-8 %q", invalid)
			}
		}
	}
	b := jettmpl.NewBuilder(true, 0)
	b.BoundText(jettmpl.Binding{}, "private")
	if b.Finish().Status != 500 {
		t.Fatal("allowed zero binding")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("allowed malformed field name")
		}
	}()
	jettmpl.MustBinding(`X" data-other="Title`)
}
