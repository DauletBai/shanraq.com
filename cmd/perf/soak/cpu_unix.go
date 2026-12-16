//go:build linux || darwin

package main

import (
	"syscall"
	"time"
)

// Count user and system time across all threads in the load generator.
func processCPU() time.Duration {
	var r syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
		return -1
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}
