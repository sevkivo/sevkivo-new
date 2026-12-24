// Package batch groups records into export batches by size, estimated bytes
// or age.
package batch

import (
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

// Run reads from in until it is closed, calling flush with batches of at most
// size records. A partial batch is flushed once timeout has passed since the
// previous flush, and the remainder is flushed when in closes.
//
// flush runs on the calling goroutine and may block (for example while
// retrying an export). While it blocks, in is not read, which is how
// back-pressure reaches the queue. flush owns the slice it receives.
func Run(in <-chan model.Record, size int, timeout time.Duration, flush func([]model.Record)) {
	RunLimited(in, size, 0, timeout, flush)
}

// RunLimited is Run with an additional byte budget: a batch is also flushed
// when its estimated encoded size would exceed maxBytes (0 = no byte limit).
// A single record larger than the budget is still sent, alone.
func RunLimited(in <-chan model.Record, size, maxBytes int, timeout time.Duration, flush func([]model.Record)) {
	if size < 1 {
		size = 1
	}
	buf := make([]model.Record, 0, size)
	pending := 0 // estimated bytes in buf
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	emit := func() {
		if len(buf) == 0 {
			return
		}
		out := buf
		buf = make([]model.Record, 0, size)
		pending = 0
		flush(out)
	}
	rearm := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(timeout)
	}

	for {
		select {
		case rec, ok := <-in:
			if !ok {
				emit()
				return
			}
			sz := 0
			if maxBytes > 0 {
				sz = estimateSize(&rec)
				// Would overflow the budget: send what we have first.
				if len(buf) > 0 && pending+sz > maxBytes {
					emit()
					rearm()
				}
			}
			buf = append(buf, rec)
			pending += sz
			if len(buf) >= size || (maxBytes > 0 && pending >= maxBytes) {
				emit()
				rearm()
			}
		case <-timer.C:
			emit()
			timer.Reset(timeout)
		}
	}
}

// estimateSize is a cheap upper-ish bound of the record's JSON size: payload
// bytes plus a fixed overhead per field. Resource attributes are counted per
// record even though the encoder shares them, which errs on the safe side.
func estimateSize(r *model.Record) int {
	n := 128 + len(r.Body) + len(r.TraceID) + len(r.SpanID)
	for k, v := range r.Attributes {
		n += len(k) + len(v) + 32
	}
	for k, v := range r.Resource {
		n += len(k) + len(v) + 32
	}
	return n
}
