package main

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	var buf bytes.Buffer
	if err := printVersion(&buf, true); err != nil {
		t.Fatal(err)
	}
	var got buildInfo
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != version || got.Go != runtime.Version() || got.OS != runtime.GOOS || got.Arch != runtime.GOARCH {
		t.Fatal(got)
	}
	buf.Reset()
	if err := printVersion(&buf, false); err != nil || !strings.HasPrefix(buf.String(), "shnrq "+version+" (") {
		t.Fatalf("%q: %v", buf.String(), err)
	}
	if run([]string{"version", "-json", "extra"}) == nil || run([]string{"version", "-unknown"}) == nil {
		t.Fatal("accepted unexpected version arguments")
	}
}
