package main

import (
	"syscall"
	"time"
)

// Each blocked syscall occupies an OS thread. The generator limits this
// mode to 32 workers. Recompute against the original monotonic deadline
// after a signal so interruptions never shift subsequent arrivals.
func linuxWait(due time.Time) (time.Time, error) {
	for {
		now := time.Now()
		remaining := due.Sub(now)
		if remaining <= 0 {
			return now, nil
		}
		ts := syscall.NsecToTimespec(int64(remaining))
		if err := syscall.Nanosleep(&ts, nil); err != nil && err != syscall.EINTR {
			return time.Time{}, err
		}
	}
}
