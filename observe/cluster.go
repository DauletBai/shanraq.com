package observe

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// ClusterSnapshot contains positional IDs, never connection strings or raw errors.
// Counts and recent transitions cover only this process lifetime.
type ClusterSnapshot struct {
	Version                     int
	Kind                        string
	Started, Updated            time.Time
	Stopped                     bool
	Nodes                       []ClusterNode
	Events                      []ClusterEvent
	PrimaryChanges, Unconfirmed uint64
}

type ClusterNode struct {
	State                string
	Checked              time.Time
	ProbeUS              []int64
	Open, InUse, MaxOpen int
	Waits                int64
	Restarts             uint64
}

type ClusterEvent struct {
	At       time.Time
	Node     int
	From, To string
}

// ClusterMonitor stores the last 30 probe durations per node and 32 changes.
// A node's zero-based index refers to its position in the startup configuration.
type ClusterMonitor struct {
	mu   sync.Mutex
	data ClusterSnapshot
}

// NewClusterMonitor creates a gateway, replicas or postgres monitor.
// It panics on an unknown kind or a node count outside 1 to 32.
func NewClusterMonitor(kind string, count int) *ClusterMonitor {
	if (kind != "gateway" && kind != "replicas" && kind != "postgres") || count < 1 || count > 32 {
		panic("observe: invalid cluster kind or size")
	}
	m := &ClusterMonitor{data: ClusterSnapshot{Version: 1, Kind: kind, Started: time.Now().UTC(), Nodes: make([]ClusterNode, count)}}
	for i := range m.data.Nodes {
		m.data.Nodes[i].State = "checking"
	}
	return m
}

// Record records one probe or lifecycle event. Negative durations omit a sample.
func (m *ClusterMonitor) Record(index int, state string, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := &m.data
	n := &d.Nodes[index]
	now := time.Now().UTC()
	if elapsed >= 0 {
		if len(n.ProbeUS) == 30 {
			n.ProbeUS = slices.Delete(n.ProbeUS, 0, 1)
		}
		n.ProbeUS = append(n.ProbeUS, elapsed.Microseconds())
	}
	if n.State != state {
		if len(d.Events) == 32 {
			d.Events = slices.Delete(d.Events, 0, 1)
		}
		d.Events = append(d.Events, ClusterEvent{now, index + 1, n.State, state})
		if state == "restarting" {
			n.Restarts++
		}
	}
	n.State, n.Checked, d.Updated = state, now, now
}

func (m *ClusterMonitor) Snapshot() ClusterSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.data
	d.Events = slices.Clone(d.Events)
	d.Nodes = slices.Clone(d.Nodes)
	for i := range d.Nodes {
		d.Nodes[i].ProbeUS = slices.Clone(d.Nodes[i].ProbeUS)
	}
	return d
}

// StartClusterExport publishes a private snapshot every five seconds. Give
// each process its own file in a trusted directory outside the document root.
// Call the returned function during shutdown to publish the stopped state.
func StartClusterExport(path string, sample func() ClusterSnapshot) (func(), error) {
	if !filepath.IsAbs(path) || sample == nil {
		return nil, errors.New("observe: expected an absolute cluster file and sampler")
	}
	first := sample()
	// A mistaken flag must not replace an application binary or configuration.
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Size() > 64<<10 {
			return nil, errors.New("observe: invalid cluster file")
		}
		var previous ClusterSnapshot
		raw, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(raw, &previous) != nil || previous.Version != 1 || previous.Kind != first.Kind || len(previous.Nodes) == 0 {
			return nil, errors.New("observe: expected a matching cluster report")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	publish := func(d ClusterSnapshot, stopped bool) error {
		d.Stopped = stopped
		f, err := os.CreateTemp(filepath.Dir(path), ".cluster-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(d)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		return os.Rename(f.Name(), path)
	}
	if err := publish(first, false); err != nil {
		return nil, err
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			stopped := false
			select {
			case <-stop:
				stopped = true
			case <-ticker.C:
			}
			if err := publish(sample(), stopped); err != nil {
				slog.Error("cluster export failed", "error", err)
			}
			if stopped {
				return
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop); <-done }), nil
}
