package postgres

import (
	"errors"
	"strconv"
	"strings"
	"sync"
)

// MaxBatchRows bounds the number of rows in a VALUES list.
const MaxBatchRows = 256

// BatchValues builds the parameter groups following VALUES in row-major order.
// Only the dimensions affect SQL. Pass all data separately to ExecContext.
func BatchValues(rows, columns int) (string, error) {
	if rows < 1 || rows > MaxBatchRows || columns < 1 || columns > 128 {
		return "", errors.New("postgres: expected 1 to 256 rows and 1 to 128 columns")
	}
	if columns > len(narrowValues) {
		return buildValues(rows, columns), nil
	}
	cached := &narrowValues[columns-1]
	cached.once.Do(func() {
		cached.sql = buildValues(MaxBatchRows, columns)
		row := 0
		for i := range len(cached.sql) {
			if cached.sql[i] == ')' {
				cached.ends[row] = uint16(i + 1)
				row++
			}
		}
	})
	return cached.sql[:cached.ends[rows-1]], nil
}

// One immutable VALUES list per common width, initialized on first use.
// Prefixes share storage. Even 256 rows of four columns fit in 16-bit
// offsets. No argument values or application SQL are retained.
var narrowValues [4]struct {
	once sync.Once
	sql  string
	ends [MaxBatchRows]uint16
}

func buildValues(rows, columns int) string {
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
	return buf.String()
}

// BatchIDs encodes up to MaxBatchRows signed IDs for one bound text
// parameter cast to bigint[]. It preserves order and repetitions for
// unnest WITH ORDINALITY. An ANY predicate treats repeated IDs as one.
func BatchIDs(ids []int64) (string, error) {
	if len(ids) > MaxBatchRows {
		return "", errors.New("postgres: too many batch IDs")
	}
	var buf strings.Builder
	buf.Grow(2 + len(ids)*10)
	buf.WriteByte('{')
	var scratch [20]byte
	for i, id := range ids {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(strconv.AppendInt(scratch[:0], id, 10))
	}
	buf.WriteByte('}')
	return buf.String(), nil
}
