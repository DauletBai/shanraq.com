package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func local(t *testing.T, opts Options) *Store {
	t.Helper()
	b, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	s, err := New(b, NewMemoryCatalog(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testImage(t *testing.T, w, h int, jpg bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: 255, A: 128})
	var buf bytes.Buffer
	var err error
	if jpg {
		err = jpeg.Encode(&buf, img, nil)
	} else {
		err = png.Encode(&buf, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTypesAndImages(t *testing.T) {
	s := local(t, Options{MaxBytes: 1024, MaxPixels: 128})
	ctx := t.Context()
	for _, tt := range []struct {
		name, data string
		want       error
	}{
		{"../path.txt", "hi", ErrName}, {"a\\file.txt", "hi", ErrName}, {"a\n.txt", "hi", ErrName}, {"a.txt", "", ErrType},
		{"x.txt", "<html>embedded</html>", ErrType}, {"x.txt", "a\x00b", ErrType}, {"x.pdf", "not PDF", ErrType},
		{"x.pdf", "%PDF-1.4\n%%EOF", nil}, {"x.jpg", "\xff\xd8\xff", ErrType}, {"x.svg", "<svg/>", ErrType},
		{"x.png", string(testImage(t, 16, 9, false)), ErrPixels}, {"x.txt", strings.Repeat("z", 1025), ErrTooLarge},
		{"x.txt", strings.Repeat("z", 1024), nil},
	} {
		if _, err := s.Upload(ctx, "sam", tt.name, strings.NewReader(tt.data), false); !errors.Is(err, tt.want) {
			t.Errorf("%q: got %v want %v", tt.name, err, tt.want)
		}
	}
	for _, jpg := range []bool{true, false} {
		b := testImage(t, 16, 8, jpg)
		name := "test.png"
		if jpg {
			name = "test.JPEG"
		}
		f, err := s.Upload(ctx, "sam", name, bytes.NewReader(b), false)
		if err != nil || f.Width != 16 || f.Height != 8 {
			t.Fatal(f, err)
		}
		thumb, err := Thumbnail(b, 8)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(thumb))
		if err != nil || img.Bounds().Dx() != 8 || img.Bounds().Dy() != 4 {
			t.Fatal("bad dimensions")
		}
		if _, _, _, alpha := img.At(0, 0).RGBA(); !jpg && alpha != 32*257 {
			t.Fatal("incorrect alpha", alpha)
		}
	}
	b := local(t, Options{AllowedTypes: []string{"image/png"}})
	if _, err := b.Upload(ctx, "sam", "t.txt", strings.NewReader("text"), false); err != ErrType {
		t.Fatal(err)
	}
	if _, err := New(s.backend, s.catalog, Options{SigningKey: make([]byte, 32)}); err == nil {
		t.Fatal("zero key")
	}
}

type brokenCatalog struct{ Catalog }

func (brokenCatalog) add(context.Context, string, File) error {
	return errors.New("catalog unavailable")
}

func TestLocalAndRollback(t *testing.T) {
	s := local(t, Options{})
	dir := s.backend.(*Local).root.Name()
	ctx := t.Context()
	s.catalog = brokenCatalog{s.catalog}
	if _, err := s.Upload(ctx, "sam", "test.txt", strings.NewReader("text"), true); err == nil {
		t.Fatal("expected failure")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "public")); err != nil || len(entries) != 0 {
		t.Fatal("orphaned file")
	}
	if err := os.Symlink("../public", filepath.Join(dir, "private", "link")); err == nil {
		if _, err = s.backend.get(ctx, "private/link", 100); !errors.Is(err, ErrNotFound) {
			t.Fatal("accepted symlink")
		}
	}
	if _, err := s.backend.get(ctx, "../outside", 100); err == nil {
		t.Fatal("escaped storage root")
	}
}

func TestConcurrentFiles(t *testing.T) {
	s := local(t, Options{})
	ctx := t.Context()
	var wg sync.WaitGroup
	for n := range 25 {
		wg.Go(func() {
			data := fmt.Sprint(n)
			f, err := s.Upload(ctx, "sam", "same.txt", strings.NewReader(data), false)
			if err != nil {
				t.Error(err)
				return
			}
			_, b, err := s.Download(ctx, "sam", f.ID)
			if err != nil || string(b) != data {
				t.Error("wrong bytes")
			}
		})
	}
	wg.Wait()
	page, err := s.List(ctx, "sam", 0)
	if err != nil || len(page.Items) != 20 || page.Next == 0 {
		t.Fatal("page 1", err)
	}
	page, err = s.List(ctx, "sam", page.Next)
	if err != nil || len(page.Items) != 5 || page.Next != 0 {
		t.Fatal("page 2", err)
	}
}
