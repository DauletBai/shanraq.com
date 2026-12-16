//go:build !linux

package main

import "time"

func linuxWait(time.Time) (time.Time, error) { return time.Time{}, errLinuxTimer }
