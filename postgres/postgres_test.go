package postgres

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestScript(t *testing.T) {
	files := fstest.MapFS{
		"migrations/002_b.up.sql":   {Data: []byte("SELECT 222;")},
		"migrations/001_a.up.sql":   {Data: []byte("SELECT 111;")},
		"migrations/001_a.down.sql": {Data: []byte("DROP TABLE x;")},
	}
	script, err := Script(files, "migrations")
	if err != nil || strings.Contains(script, "DROP TABLE") || !strings.Contains(script, "SELECT 111") || strings.Index(script, "SELECT 111") >= strings.Index(script, "SELECT 222") {
		t.Fatalf("%v %s", err, script)
	}
	for _, body := range []string{"", "$shanraq$", "$statement$"} {
		files["seeds/data.sql"] = &fstest.MapFile{Data: []byte(body)}
		if _, err = Script(files, "seeds"); err == nil {
			t.Error(body)
		}
	}
}
