package batch

import (
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestFlushBySize(t *testing.T) {
	in := make(chan model.Record, 10)
	for i := 0; i < 5; i++ {
		in <- model.Record{}
	}
	close(in)
	var sizes []int
	Run(in, 2, time.Hour, func(b []model.Record) { sizes = append(sizes, len(b)) })
	if len(sizes) != 3 || sizes[0] != 2 || sizes[1] != 2 || sizes[2] != 1 {
		t.Errorf("sizes = %v, want [2 2 1]", sizes)
	}
}

func TestFlushByTimeout(t *testing.T) {
	in := make(chan model.Record)
	got := make(chan int, 1)
	go Run(in, 100, 20*time.Millisecond, func(b []model.Record) { got <- len(b) })
	in <- model.Record{}
	select {
	case n := <-got:
		if n != 1 {
			t.Errorf("batch size = %d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("partial batch was not flushed on timeout")
	}
	close(in)
}
