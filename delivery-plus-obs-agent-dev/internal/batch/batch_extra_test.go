package batch

// Added during verification; not compiled or run yet.

import (
	"strings"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestFlushByEstimatedBytes(t *testing.T) {
	rec := func(n int) model.Record { return model.Record{Body: strings.Repeat("x", n)} }
	// estimateSize = 128 + body, so 100-byte bodies cost 228 and the 1000-byte one 1128.
	in := make(chan model.Record, 10)
	for _, n := range []int{100, 100, 100, 1000, 100} {
		in <- rec(n)
	}
	close(in)
	var sizes []int
	RunLimited(in, 100, 500, time.Hour, func(b []model.Record) { sizes = append(sizes, len(b)) })
	want := []int{2, 1, 1, 1} // [r1 r2] [r3] [r4 alone, over budget] [r5]
	if len(sizes) != len(want) {
		t.Fatalf("sizes = %v, want %v", sizes, want)
	}
	for i := range want {
		if sizes[i] != want[i] {
			t.Fatalf("sizes = %v, want %v", sizes, want)
		}
	}
}

func TestZeroByteBudgetMeansUnlimited(t *testing.T) {
	in := make(chan model.Record, 4)
	for i := 0; i < 3; i++ {
		in <- model.Record{Body: strings.Repeat("x", 1<<20)}
	}
	close(in)
	var sizes []int
	RunLimited(in, 10, 0, time.Hour, func(b []model.Record) { sizes = append(sizes, len(b)) })
	if len(sizes) != 1 || sizes[0] != 3 {
		t.Errorf("sizes = %v, want [3]", sizes)
	}
}
