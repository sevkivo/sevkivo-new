// Package queue is the bounded in-memory buffer between the processing
// stages and the batcher. Its size is fixed, so memory use is bounded no
// matter how slow or unavailable the backend is.
package queue

import (
	"context"
	"errors"
	"sync"

	"github.com/delivery-plus/obs-agent/internal/model"
)

const (
	// PolicyBlock makes Push wait for space. The pressure travels back to the
	// file tailers, which simply stop reading; the containers are never
	// blocked and Docker keeps the data on disk until its own rotation
	// removes it.
	PolicyBlock = "block"
	// PolicyDropNewest makes Push fail immediately when the queue is full.
	PolicyDropNewest = "drop_newest"
)

// ErrFull is returned by Push when the queue is full and the policy is drop_newest.
var ErrFull = errors.New("queue full")

type Queue struct {
	ch     chan model.Record
	policy string
	once   sync.Once
}

func New(size int, policy string) *Queue {
	if size < 1 {
		size = 1
	}
	return &Queue{ch: make(chan model.Record, size), policy: policy}
}

// Push enqueues rec. It returns nil on success, ErrFull when the record was
// dropped by policy, or ctx.Err() when ctx ended while waiting.
// Push must not be called after Close.
func (q *Queue) Push(ctx context.Context, rec model.Record) error {
	if q.policy == PolicyDropNewest {
		select {
		case q.ch <- rec:
			return nil
		default:
			return ErrFull
		}
	}
	select {
	case q.ch <- rec:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// C is the consumer side. It is closed after Close, once drained.
func (q *Queue) C() <-chan model.Record { return q.ch }

func (q *Queue) Len() int { return len(q.ch) }
func (q *Queue) Cap() int { return cap(q.ch) }

// Close signals that no more records will be pushed. Call it only after all
// producers have stopped. It is safe to call more than once.
func (q *Queue) Close() { q.once.Do(func() { close(q.ch) }) }
