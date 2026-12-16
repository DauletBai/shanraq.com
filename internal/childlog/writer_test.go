package childlog

import (
	"strings"
	"testing"
)

func TestListening(t *testing.T) {
	var dst strings.Builder
	address := make(chan string, 2)
	w := Listening(&dst, true, address)
	lines := []string{
		strings.Repeat("x", 8000),
		`{"msg":"listening","addr":"127.0.0.1:1234","production":false}`,
		`{"msg":"listening","addr":"127.0.0.1:1234","production":true,"tls":true}`,
		`{"msg":"listening","addr":"0.0.0.0:1234","production":true}`,
		`{"msg":"listening","addr":"127.0.0.1:0","production":true}`,
		`{"msg":"listening","addr":"127.0.0.1:8081","production":true}`,
		`{"msg":"listening","addr":"127.0.0.1:8082","production":true}`,
	}
	input := strings.Join(lines, "\n") + "\n"
	for i := 0; i < len(input); i += 17 {
		_, err := w.Write([]byte(input[i:min(i+17, len(input))]))
		if err != nil {
			t.Fatal(err)
		}
	}
	if dst.String() != input || len(address) != 1 || <-address != "127.0.0.1:8081" {
		t.Fatal("unexpected log or listener")
	}
}
