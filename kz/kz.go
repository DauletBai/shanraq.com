// Package kz formats tenge amounts.
package kz

import (
	"strconv"
	"strings"
)

func Tenge(tiyn int64) string {
	digits := strconv.FormatInt(tiyn, 10)
	var b strings.Builder
	if tiyn < 0 {
		b.WriteByte('-')
		digits = digits[1:]
	}
	if len(digits) < 3 {
		digits = strings.Repeat("0", 3-len(digits)) + digits
	}
	split := len(digits) - 2
	for i := 0; i < split; i++ {
		if i > 0 && (split-i)%3 == 0 {
			b.WriteRune('\u00a0')
		}
		b.WriteByte(digits[i])
	}
	if digits[split:] != "00" {
		b.WriteByte(',')
		b.WriteString(digits[split:])
	}
	b.WriteString("\u00a0₸")
	return b.String()
}
