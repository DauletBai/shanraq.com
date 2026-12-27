package jethttp

import "testing"

func BenchmarkWriteHeader(b *testing.B) {
	for _, method := range []string{"POST", "PUT", "PATCH"} {
		b.Run(method, func(b *testing.B) {
			header := []byte(method + " /items/42 HTTP/1.1\r\nHost: example.test\r\nContent-Type: application/json\r\nContent-Length: 34\r\n\r\n")
			var fields Fields
			b.ReportAllocs()
			for b.Loop() {
				_, got, n, ok := ParseBackend(header, &fields)
				if !ok || got != method || n != 34 {
					b.Fatal("write header")
				}
			}
		})
	}
}

func TestWriteHeaderBoundaries(t *testing.T) {
	const start = "PATCH /items/42 HTTP/1.1\r\nHost: example.test\r\n"
	const media = "Content-Type: application/json\r\n"
	const lower = "content-type: application/json\r\n"
	const length = "Content-Length: 65536\r\n"
	for _, lines := range []string{media + length, length + media, lower + length, "Content-Type: Application/JSON\r\n" + length, media + "content-length: 65536\r\n"} {
		var fields Fields
		input := []byte(start + lines + "\r\n")
		_, method, size, ok := ParseBackend(input, &fields)
		if !ok || method != "PATCH" || size != MaxBody {
			t.Errorf("rejected %q", lines)
		}
		for i := range input {
			if _, _, _, ok := ParseBackend(input[:i], &fields); ok {
				t.Fatalf("accepted truncated header at %d", i)
			}
		}
	}
	for _, lines := range []string{
		media + lower + length, lower + media + length,
		media + length + "content-length: 2\r\n",
		media + "Content-Length: 1 \r\n", media + "Content-Length: 01\r\n",
		media + "Content-Length: 100000\r\n", media + "Content-Length: 65537\r\n",
		media + "Content-Length: 1\rX", length + "Content-Type: application/json \r\n",
	} {
		var fields Fields
		if _, _, _, ok := ParseBackend([]byte(start+lines+"\r\n"), &fields); ok {
			t.Errorf("accepted invalid fields %q", lines)
		}
	}
}
