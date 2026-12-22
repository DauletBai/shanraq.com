//go:build shanraq_perf

package tcp

import (
	"context"
	"sync"
	"time"
)

// The comparison adapters don't all expose connection-local storage.
// Give them the same batched crypto/rand generator using a pool of cursors.
var benchmarkIDs = sync.Pool{New: func() any { return new(requestIDs) }}

func BenchmarkID() string {
	ids := benchmarkIDs.Get().(*requestIDs)
	id := ids.next()
	benchmarkIDs.Put(ids)
	return id
}

// BenchmarkAction mirrors the polling lifecycle in api.run, including
// the inline defer. Avoid charging adapters for a cancel closure.
func BenchmarkAction(parent context.Context, timeout time.Duration, in Input, action Action) Reply {
	ctx := newPollingContext(parent, in.ID, timeout)
	defer ctx.finish()
	if ctx.Err() != nil {
		panic("expired before dispatch")
	}
	r := action(ctx, in)
	if ctx.Err() != nil || (r.Status != 204 && !validJSON(r.Body)) || (r.Status == 204 && len(r.Body) != 0) {
		panic("invalid response")
	}
	r.ID = in.ID
	return r
}
