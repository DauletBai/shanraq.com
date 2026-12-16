package observe

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClusterWindow(t *testing.T) {
	m := NewClusterMonitor("replicas", 2)
	for i := range 40 {
		m.Record(1, []string{"ready", "unavailable"}[i%2], time.Duration(i)*time.Microsecond)
	}
	m.Record(1, "restarting", -1)
	d := m.Snapshot()
	n := d.Nodes[1]
	if len(n.ProbeUS) != 30 || n.ProbeUS[0] != 10 || n.ProbeUS[29] != 39 || n.Restarts != 1 || len(d.Events) != 32 || d.Events[31].Node != 2 || d.Nodes[0].State != "checking" {
		t.Fatal(d)
	}
	n.ProbeUS[0] = -1
	d.Events[31].Node = 3
	d.Nodes[1].State = "ready"
	next := m.Snapshot()
	if next.Nodes[1].ProbeUS[0] != 10 || next.Events[31].Node != 2 || next.Nodes[1].State != "restarting" || !next.Updated.Equal(d.Updated) {
		t.Fatal("snapshot changed without a new observation")
	}
}

func TestPrivateClusterExport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.json")
	m := NewClusterMonitor("gateway", 1)
	if _, err := StartClusterExport("relative.json", m.Snapshot); err == nil {
		t.Fatal("relative path accepted")
	}
	read := func() ClusterSnapshot {
		t.Helper()
		var d ClusterSnapshot
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &d) != nil || d.Kind != "gateway" || d.Version != 1 {
			t.Fatalf("snapshot %s: %v", b, err)
		}
		return d
	}
	stop, err := StartClusterExport(path, m.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if d := read(); d.Stopped || !d.Updated.IsZero() {
		t.Fatal(d)
	}
	m.Record(0, "ready", time.Millisecond)
	stop()
	if d := read(); !d.Stopped || d.Nodes[0].ProbeUS[0] != 1000 {
		t.Fatal(d)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if info, err := os.Stat(path); err != nil || (os.PathSeparator == '/' && info.Mode().Perm() != 0600) {
		t.Fatal(info, err)
	}
	restart, err := StartClusterExport(path, m.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	restart()
	if stop, err := StartClusterExport(path, NewClusterMonitor("replicas", 1).Snapshot); err == nil {
		stop()
		t.Fatal("overwrote another producer's report")
	}
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if stop, err := StartClusterExport(path, m.Snapshot); err == nil {
		stop()
		t.Fatal("overwrote an unrelated file")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "keep" {
		t.Fatal(string(raw), err)
	}
}
