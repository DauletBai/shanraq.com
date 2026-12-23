package ws

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// Count distinct replying peers instead of all upgraded sockets. Only the
// reader owns its last window. No per-peer registry or background timer.
const (
	replyWindow  = 16 * time.Millisecond
	quietWindows = 3
)

type replyScheduler struct {
	start time.Time
	// A positive value enables yielding in that window only. A negative
	// value encodes the last window to skip after saturation.
	// Zero samples without yielding. A stale decision never spans a gap.
	mode          atomic.Int64
	mu            sync.Mutex
	window        int64
	active, procs int
}

func (s *replyScheduler) shouldYield(last *int64, now time.Time) bool {
	w := int64(now.Sub(s.start)/replyWindow) + 1
	return s.observe(last, w)
}

func (s *replyScheduler) observe(last *int64, w int64) bool {
	mode := s.mode.Load()
	if *last == w {
		return mode == w
	}
	*last = w
	if mode > -w {
		s.record(w)
	}
	// A single reply in a window is not a sustained stream.
	return false
}

func (s *replyScheduler) record(w int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w < s.window || s.mode.Load() <= -w {
		return
	}
	if w != s.window {
		s.advance(w, runtime.GOMAXPROCS(0))
	}
	s.active++
	if s.active > replyLimit(s.procs) {
		// Stop yielding immediately on a burst. Further readers can
		// bypass the lock for three more windows.
		s.mode.Store(-(w + quietWindows))
	}
}

// Only yield in measured ranges. On wider runtimes keep sampling
// occasionally so a later reduction in GOMAXPROCS is detected.
func replyLimit(procs int) int {
	switch procs {
	case 1:
		return 8
	case 2:
		return 10
	default:
		return 0
	}
}

func (s *replyScheduler) advance(w int64, procs int) {
	if w == s.window+1 && procs == s.procs &&
		s.active >= 6 && s.active <= replyLimit(procs) {
		s.mode.Store(w)
	} else {
		s.mode.Store(0)
	}
	s.window, s.active, s.procs = w, 0, procs
}
