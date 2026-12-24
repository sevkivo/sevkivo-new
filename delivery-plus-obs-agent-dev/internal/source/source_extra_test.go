package source

// Added during verification (see VERIFICATION_REPORT.md). These tests were
// written without a Go toolchain and have not been compiled or run yet. They
// reuse the helpers in source_test.go (collector, start, setupContainer,
// appendTo, newCP, testConfig, cid).

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
)

// newTestTailer returns a tailer wired only for consume(): it records the
// emitted lines and has a small line limit.
func newTestTailer(maxLine int, lines *[]string) (*tailer, *metrics.Counter) {
	reg := metrics.New()
	tooLong := reg.Counter("dropped_total", "", "reason", "line_too_long")
	return &tailer{
		c:       container{ID: "c1", Name: "c1"},
		maxLine: maxLine,
		emit: func(_ context.Context, raw model.Raw) bool {
			*lines = append(*lines, string(raw.Line))
			return true
		},
		linesRead: reg.Counter("lines_total", ""),
		tooLong:   tooLong,
	}, tooLong
}

func TestConsumeOffsetAccounting(t *testing.T) {
	ctx := context.Background()

	t.Run("partial line across chunks", func(t *testing.T) {
		var lines []string
		tl, _ := newTestTailer(1024, &lines)
		st := &state{saved: -1}
		// "ab" has no newline yet; "c\nde" completes "abc\n" and leaves "de" pending.
		steps := []struct {
			chunk      string
			wantLines  string
			wantOffset int64
		}{
			{"ab", "", 0},
			{"c\nde", "abc", 4},
			{"f\n", "abc,def", 8},
		}
		for _, s := range steps {
			if !tl.consume(ctx, st, []byte(s.chunk)) {
				t.Fatal("consume returned false")
			}
			if got := strings.Join(lines, ","); got != s.wantLines || st.offset != s.wantOffset {
				t.Fatalf("after %q: lines=%q offset=%d, want lines=%q offset=%d", s.chunk, got, st.offset, s.wantLines, s.wantOffset)
			}
		}
	})

	t.Run("over-long line spanning chunks is discarded and counted once", func(t *testing.T) {
		var lines []string
		tl, tooLong := newTestTailer(4, &lines)
		st := &state{saved: -1}
		tl.consume(ctx, st, []byte("12345678")) // exceeds the limit before any newline
		if st.offset != 0 || !st.discarding {
			t.Fatalf("offset=%d discarding=%v, want 0/true", st.offset, st.discarding)
		}
		tl.consume(ctx, st, []byte("9\nok\n")) // rest of the long line, then a good line
		if got := strings.Join(lines, ","); got != "ok" {
			t.Errorf("lines = %q, want only ok", got)
		}
		if st.offset != 13 { // "123456789\nok\n"
			t.Errorf("offset = %d, want 13", st.offset)
		}
		if tooLong.Value() != 1 {
			t.Errorf("line_too_long = %d, want 1", tooLong.Value())
		}
	})

	t.Run("over-long line inside one chunk", func(t *testing.T) {
		var lines []string
		tl, tooLong := newTestTailer(4, &lines)
		st := &state{saved: -1}
		tl.consume(ctx, st, []byte("123456\nab\n"))
		if got := strings.Join(lines, ","); got != "ab" || st.offset != 10 || tooLong.Value() != 1 {
			t.Errorf("lines=%q offset=%d tooLong=%d", got, st.offset, tooLong.Value())
		}
	})

	t.Run("line of exactly the limit is kept", func(t *testing.T) {
		var lines []string
		tl, tooLong := newTestTailer(4, &lines)
		st := &state{saved: -1}
		tl.consume(ctx, st, []byte("abcd")) // pending, exactly at the limit
		tl.consume(ctx, st, []byte("\n"))
		if got := strings.Join(lines, ","); got != "abcd" || tooLong.Value() != 0 || st.offset != 5 {
			t.Errorf("lines=%q tooLong=%d offset=%d", got, tooLong.Value(), st.offset)
		}
	})

	t.Run("empty lines advance the offset but emit nothing", func(t *testing.T) {
		var lines []string
		tl, _ := newTestTailer(1024, &lines)
		st := &state{saved: -1}
		tl.consume(ctx, st, []byte("\n\nx\n"))
		if got := strings.Join(lines, ","); got != "x" || st.offset != 4 {
			t.Errorf("lines=%q offset=%d", got, st.offset)
		}
	})

	t.Run("refused emit leaves the offset at the start of that line", func(t *testing.T) {
		var lines []string
		tl, _ := newTestTailer(1024, &lines)
		tl.emit = func(context.Context, model.Raw) bool { return false } // ctx ended
		st := &state{saved: -1}
		if tl.consume(ctx, st, []byte("first\nsecond\n")) {
			t.Fatal("consume must report the refusal")
		}
		if st.offset != 0 {
			t.Errorf("offset = %d, want 0 (line was not accepted)", st.offset)
		}
	})
}

func TestResumeAfterRotationWhileAgentWasDown(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "a1\na2\n")
	stateDir := t.TempDir()

	cp, err := LoadCheckpoints(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	col1 := &collector{}
	stop := start(t, testConfig(root), cp, col1)
	col1.waitFor(t, 2)
	stop() // final checkpoint flush: inode of the old file, offset 6

	// The agent is down. Docker rotates the file and the app keeps logging.
	if err := os.Rename(logPath, logPath+".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("b1\nb2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cp2, err := LoadCheckpoints(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	col2 := &collector{}
	stop2 := start(t, testConfig(root), cp2, col2)
	defer stop2()
	col2.waitFor(t, 2)
	time.Sleep(60 * time.Millisecond) // give a duplicate a chance to show up
	if got := strings.Join(col2.snapshot(), ","); got != "b1,b2" {
		t.Errorf("after restart lines = %q, want b1,b2 (new file from its start, no a1/a2 replay)", got)
	}
}

func TestResumeAfterTruncationWhileAgentWasDown(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "long-first-line\nlong-second-line\n")
	stateDir := t.TempDir()

	cp, _ := LoadCheckpoints(stateDir)
	col1 := &collector{}
	stop := start(t, testConfig(root), cp, col1)
	col1.waitFor(t, 2)
	stop()

	// Same inode, but now shorter than the checkpoint offset.
	if err := os.Truncate(logPath, 0); err != nil {
		t.Fatal(err)
	}
	appendTo(t, logPath, "x\n")

	cp2, _ := LoadCheckpoints(stateDir)
	col2 := &collector{}
	stop2 := start(t, testConfig(root), cp2, col2)
	defer stop2()
	if got := col2.waitFor(t, 1); got[0] != "x" {
		t.Errorf("lines = %v, want [x]", got)
	}
}

func TestRemovedContainerStopsTailerAndDropsCheckpoint(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "one\n")
	cp := newCP(t)
	col := &collector{}
	stop := start(t, testConfig(root), cp, col)
	defer stop()
	col.waitFor(t, 1)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := cp.Get(cid); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := cp.Get(cid); !ok {
		t.Fatal("tailer never recorded a checkpoint")
	}

	if err := os.RemoveAll(filepath.Join(root, cid)); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := cp.Get(cid); !ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("checkpoint of a removed container was not deleted")
}

func TestSourceStopsAllGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()

	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "x\n")
	col := &collector{}
	stop := start(t, testConfig(root), newCP(t), col)
	col.waitFor(t, 1)
	stop()

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		buf := make([]byte, 1<<16)
		buf = buf[:runtime.Stack(buf, true)]
		t.Errorf("goroutines: %d before, %d after Source.Run returned\n%s", before, n, buf)
	}
}
