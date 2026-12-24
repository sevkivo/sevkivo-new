package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestDropNewestWhenFull(t *testing.T) {
	q := New(2, PolicyDropNewest)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := q.Push(ctx, model.Record{Body: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Push(ctx, model.Record{}); !errors.Is(err, ErrFull) {
		t.Fatalf("err = %v, want ErrFull", err)
	}
	if q.Len() != 2 || q.Cap() != 2 {
		t.Errorf("len/cap = %d/%d", q.Len(), q.Cap())
	}
}

func TestBlockPolicyWaitsAndHonoursContext(t *testing.T) {
	q := New(1, PolicyBlock)
	if err := q.Push(context.Background(), model.Record{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := q.Push(ctx, model.Record{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}

	// A consumer frees space, so a blocked Push completes.
	done := make(chan error, 1)
	go func() { done <- q.Push(context.Background(), model.Record{Body: "late"}) }()
	<-q.C()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Push did not unblock")
	}
}

func TestCloseDrainsThenEnds(t *testing.T) {
	q := New(4, PolicyBlock)
	_ = q.Push(context.Background(), model.Record{Body: "a"})
	q.Close()
	q.Close() // idempotent
	n := 0
	for range q.C() {
		n++
	}
	if n != 1 {
		t.Errorf("drained %d records", n)
	}
}
