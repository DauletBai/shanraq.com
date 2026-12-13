package scaffold

import "testing"

func TestPostgresSystemColumns(t *testing.T) {
	for _, name := range []string{"ctid", "xmin", "xmax", "cmin", "cmax", "tableoid"} {
		if _, err := parse("shipments", []string{name + ":string"}); err == nil {
			t.Errorf("accepted PostgreSQL system column %q", name)
		}
	}
	if _, err := parse("shipments", []string{"external_ctid:string", "xmin_version:int64"}); err != nil {
		t.Fatal(err)
	}
}
