package postgres

import (
	"errors"
	"strconv"
	"strings"
)

// MaxBatchRows bounds a generated INSERT or GetMany lookup.
const MaxBatchRows = 256

// BatchValues builds the parameter groups following VALUES in row-major order.
// Only the dimensions affect SQL. Pass all data separately to ExecContext.
func BatchValues(rows, columns int) (string, error) {
	if rows < 1 || rows > MaxBatchRows || columns < 1 || columns > 128 {
		return "", errors.New("postgres: expected 1 to 256 rows and 1 to 128 columns")
	}
	// Reserve for the widest placeholder. Builder.String reuses this buffer.
	var buf strings.Builder
	var scratch [1024]byte // One row needs at most 128 * 7 + 2 bytes.
	width := len(strconv.AppendInt(scratch[:0], int64(rows*columns), 10))
	rowSize := columns*(width+2) + 2
	buf.Grow(rows * rowSize)
	part := scratch[:0]
	n := int64(1)
	for i := range rows {
		if cap(part)-len(part) < rowSize {
			buf.Write(part)
			part = part[:0]
		}
		if i > 0 {
			part = append(part, ',')
		}
		part = append(part, '(')
		for j := range columns {
			if j > 0 {
				part = append(part, ',')
			}
			part = append(part, '$')
			part = strconv.AppendInt(part, n, 10)
			n++
		}
		part = append(part, ')')
	}
	buf.Write(part)
	return buf.String(), nil
}
