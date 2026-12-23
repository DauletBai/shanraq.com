// Package cluster records transport-independent health snapshots.
package cluster

import (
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
