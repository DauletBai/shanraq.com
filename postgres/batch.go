package postgres

import (
	"errors"
	"strconv"
)

// MaxBatchRows bounds one generated INSERT, even with 128 writable fields.
const MaxBatchRows = 256

// BatchValues builds the parameter groups following VALUES in row-major order.
// Only the dimensions affect SQL. Pass all data separately to ExecContext.
func BatchValues(rows, columns int) (string, error) {
	if rows < 1 || rows > MaxBatchRows || columns < 1 || columns > 128 {
		return "", errors.New("postgres: expected 1 to 256 rows and 1 to 128 columns")
	}
	buf := make([]byte, 0, rows*(columns*7+2))
	n := int64(1)
	for i := range rows {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, '(')
		for j := range columns {
			if j > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, '$')
			buf = strconv.AppendInt(buf, n, 10)
			n++
		}
		buf = append(buf, ')')
	}
	return string(buf), nil
}
