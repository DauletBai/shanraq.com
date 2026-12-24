package shop

import (
	"regexp"
	"strconv"
)

var productKey = regexp.MustCompile(`^([1-9][0-9]{0,9})(?:-([a-z0-9]+(?:-[a-z0-9]+)*))?$`)

// ProductID accepts both the original numeric path segment and a readable URL.
func ProductID(segment string) int {
	if len(segment) > 75 {
		return 0
	}
	parts := productKey.FindStringSubmatch(segment)
	if parts == nil || len(parts[2]) > 64 {
		return 0
	}
	id, err := strconv.ParseInt(parts[1], 10, 32)
	if err != nil {
		return 0
	}
	return int(id)
}
