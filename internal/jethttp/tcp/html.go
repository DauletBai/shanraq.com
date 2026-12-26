package tcp

import (
	"io"
	"math/bits"
	template "shanraq.com/jettmpl/layout"
	"sync/atomic"

	"shanraq.com/internal/jethttp"
)

// Bound the staging memory retained by one idle connection.
const smallPageSize = 4096

// Only buf stays with an idle connection. large lives until frame encoding.
type pageScratch struct {
	used  atomic.Bool
	buf   []byte
	large *largePage
}

type largePage struct {
	buf []byte
	bin chan *largePage
}

// Keep at most eight idle buffers per size (960 KiB total). A miss or a
// full bin never makes a request wait for another render to finish.
var pageBins = [...]chan *largePage{
	make(chan *largePage, 8), // 8 KiB
	make(chan *largePage, 8), // 16 KiB
	make(chan *largePage, 8), // 32 KiB
	make(chan *largePage, 8), // 64 KiB
}

// BorrowHTML is for typed templates after validating the escaped byte count.
// A nil result tells the renderer to use its own storage.
func BorrowHTML(in *Input, size int) []byte {
	if size <= 0 || size > jethttp.MaxBody {
		return nil
	}
	if size <= smallPageSize {
		return in.HTMLBuffer()
	}
	p := in.page
	if p == nil || !p.used.CompareAndSwap(false, true) {
		return nil
	}
	// Round up to the next power of two in units of smallPageSize.
	shift := bits.Len(uint((size - 1) / smallPageSize))
	bin := pageBins[shift-1]
	select {
	case p.large = <-bin:
	default:
		p.large = &largePage{buf: make([]byte, smallPageSize<<shift), bin: bin}
	}
	return p.large.buf[:0:size]
}

// Call after copying into the outgoing frame, even if middleware replaced
// the reply. No pooled slice is held across the next dispatch or socket I/O.
func (p *pageScratch) releaseLarge() {
	if b := p.large; b != nil {
		p.large = nil
		clear(b.buf)
		select {
		case b.bin <- b:
		default:
		}
	}
}

// HTMLBuffer lends an empty, cleared buffer for one GET or HEAD reply.
// Pass it directly to ReplyInto or LiveInto. Other calls, including copies
// of the same Input, receive nil. Do not retain the buffer past dispatch or
// reuse it once the response is built. Use Reply for independently owned data.
func (in Input) HTMLBuffer() []byte {
	p := in.page
	if p == nil || !p.used.CompareAndSwap(false, true) {
		return nil
	}
	if p.buf == nil {
		p.buf = make([]byte, smallPageSize)
	} else {
		clear(p.buf)
	}
	return p.buf[:0]
}

type pageBuffer []byte

func (p *pageBuffer) Write(data []byte) (int, error) {
	if len(data) > jethttp.MaxBody-len(*p) {
		return 0, io.ErrShortBuffer
	}
	*p = append(*p, data...)
	return len(data), nil
}

// HTML renders only complete pages. A template error discards all output.
func HTML(t *template.Template, data any) Reply {
	return render(t, data, 0, pageHTML)
}

func render(t *template.Template, data any, hint int, media mediaType) Reply {
	buf := make(pageBuffer, 0, hint)
	if t == nil || t.Execute(&buf, data) != nil {
		return HTMLFailure()
	}
	return Reply{Status: 200, Body: buf, media: media}
}

// WebPage permits local assets for the trusted application layout.
func WebPage(t *template.Template, data any, hint int) Reply {
	return render(t, data, hint, webHTML)
}

// HTMLFailure discards all partial page content.
func HTMLFailure() Reply {
	return Reply{Status: 500, Body: []byte(`{"error":"internal_error"}`)}
}

// TextPage wraps a complete, escaped page valid through frame encoding.
func TextPage(body []byte, live bool) Reply {
	if len(body) > jethttp.MaxBody {
		return HTMLFailure()
	}
	media := pageHTML
	if live {
		media = webHTML
	}
	return Reply{Status: 200, Body: body, media: media}
}
