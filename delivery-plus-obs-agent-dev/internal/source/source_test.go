package source

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
)

const cid = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

type collector struct {
	mu    sync.Mutex
	lines []string
	meta  map[string]string
}

func (c *collector) emit(_ context.Context, raw model.Raw) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, string(raw.Line))
	c.meta = raw.Meta
	return true
}

func (c *collector) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.lines...)
}

func (c *collector) waitFor(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got := c.snapshot(); len(got) >= n {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d lines, have %v", n, c.snapshot())
	return nil
}

func testConfig(root string) config.Config {
	return config.Config{
		LogRoot:            root,
		StartAt:            "beginning",
		ScanInterval:       20 * time.Millisecond,
		PollInterval:       5 * time.Millisecond,
		MaxLineBytes:       1024,
		CheckpointInterval: time.Hour,
	}
}

func setupContainer(t *testing.T, root, id, service string) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgJSON := fmt.Sprintf(`{"Name":"/proj-%s-1","Config":{"Image":"img:1","Labels":{"com.docker.compose.service":%q,"com.docker.compose.project":"proj"}}}`, service, service)
	if err := os.WriteFile(filepath.Join(dir, "config.v2.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, id+"-json.log")
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return logPath
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := io.WriteString(f, s); err != nil {
		t.Fatal(err)
	}
}

// start runs a Source until the returned stop function is called.
func start(t *testing.T, cfg config.Config, cp *Checkpoints, col *collector) (stop func()) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(cfg, cp, col.emit, metrics.New(), log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Source.Run did not stop")
		}
	}
}

func newCP(t *testing.T) *Checkpoints {
	t.Helper()
	cp, err := LoadCheckpoints(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func TestReadsLinesAndMetadata(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "one\ntwo\n")
	col := &collector{}
	stop := start(t, testConfig(root), newCP(t), col)
	defer stop()

	got := col.waitFor(t, 2)
	if got[0] != "one" || got[1] != "two" {
		t.Errorf("lines = %v", got)
	}
	appendTo(t, logPath, "three\n")
	col.waitFor(t, 3)

	col.mu.Lock()
	defer col.mu.Unlock()
	if col.meta["service.name"] != "orders" || col.meta["container.name"] != "proj-orders-1" ||
		col.meta["container.id"] != cid[:12] || col.meta["service.namespace"] != "proj" {
		t.Errorf("meta = %v", col.meta)
	}
}

func TestPartialLineWaitsForNewline(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	col := &collector{}
	stop := start(t, testConfig(root), newCP(t), col)
	defer stop()

	appendTo(t, logPath, "hel")
	time.Sleep(60 * time.Millisecond)
	if n := len(col.snapshot()); n != 0 {
		t.Fatalf("emitted a partial line: %v", col.snapshot())
	}
	appendTo(t, logPath, "lo\n")
	if got := col.waitFor(t, 1); got[0] != "hello" {
		t.Errorf("line = %q", got[0])
	}
}

func TestOverlongLineIsSkipped(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	col := &collector{}
	stop := start(t, testConfig(root), newCP(t), col)
	defer stop()

	appendTo(t, logPath, strings.Repeat("x", 5000)+"\nok\n")
	got := col.waitFor(t, 1)
	if got[0] != "ok" {
		t.Errorf("lines = %v, want the long line skipped and \"ok\" kept", got)
	}
}

func TestRotationDoesNotLoseOrDuplicate(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	col := &collector{}
	stop := start(t, testConfig(root), newCP(t), col)
	defer stop()

	appendTo(t, logPath, "a1\na2\n")
	col.waitFor(t, 2)

	// Docker rotation: rename, then start a fresh file at the old path.
	if err := os.Rename(logPath, logPath+".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("b1\nb2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := col.waitFor(t, 4)
	if strings.Join(got, ",") != "a1,a2,b1,b2" {
		t.Errorf("lines = %v", got)
	}
}

func TestResumesFromCheckpointAfterRestart(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "old1\nold2\n")
	stateDir := t.TempDir()

	cp, _ := LoadCheckpoints(stateDir)
	col1 := &collector{}
	stop := start(t, testConfig(root), cp, col1)
	col1.waitFor(t, 2)
	stop() // flushes the checkpoint

	appendTo(t, logPath, "new1\n")
	cp2, err := LoadCheckpoints(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	col2 := &collector{}
	stop2 := start(t, testConfig(root), cp2, col2)
	defer stop2()
	got := col2.waitFor(t, 1)
	time.Sleep(50 * time.Millisecond)
	if got = col2.snapshot(); len(got) != 1 || got[0] != "new1" {
		t.Errorf("after restart lines = %v, want only [new1]", got)
	}
}

func TestStartAtEndSkipsExistingButReadsNewContainers(t *testing.T) {
	root := t.TempDir()
	logPath := setupContainer(t, root, cid, "orders")
	appendTo(t, logPath, "history\n")
	cfg := testConfig(root)
	cfg.StartAt = "end"
	col := &collector{}
	stop := start(t, cfg, newCP(t), col)
	defer stop()

	time.Sleep(80 * time.Millisecond)
	if n := len(col.snapshot()); n != 0 {
		t.Fatalf("start_at=end must skip history, got %v", col.snapshot())
	}
	appendTo(t, logPath, "live\n")
	col.waitFor(t, 1)

	// A container created after startup is read from its first line.
	id2 := strings.Repeat("9", 64)
	p2 := setupContainer(t, root, id2, "billing")
	appendTo(t, p2, "first\n")
	got := col.waitFor(t, 2)
	have := strings.Join(got, ",")
	if !strings.Contains(have, "live") || !strings.Contains(have, "first") || strings.Contains(have, "history") {
		t.Errorf("lines = %v, want live and first but not history", got)
	}
}

func TestIncludeExclude(t *testing.T) {
	s := &Source{cfg: config.Config{ExcludeServices: []string{"obs-agent"}}}
	if s.allowed(container{Service: "obs-agent"}) {
		t.Error("excluded service was allowed")
	}
	if !s.allowed(container{Service: "orders"}) {
		t.Error("service should be allowed when no include list is set")
	}
	s.cfg.IncludeServices = []string{"orders"}
	if s.allowed(container{Service: "billing", Name: "proj-billing-1"}) {
		t.Error("service not in include list was allowed")
	}
	if !s.allowed(container{Service: "orders"}) {
		t.Error("included service was rejected")
	}
	s.cfg.IncludeServices = []string{"proj-billing-1"}
	if !s.allowed(container{Service: "billing", Name: "proj-billing-1"}) {
		t.Error("matching by container name should work")
	}
}

func TestCheckpointFileRoundTripAndCorruption(t *testing.T) {
	dir := t.TempDir()
	cp, _ := LoadCheckpoints(dir)
	cp.Set("a", Checkpoint{Inode: 7, Offset: 42})
	if err := cp.Flush(); err != nil {
		t.Fatal(err)
	}
	cp2, err := LoadCheckpoints(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := cp2.Get("a"); !ok || got.Offset != 42 || got.Inode != 7 {
		t.Errorf("got %+v ok=%v", got, ok)
	}
	if err := os.WriteFile(filepath.Join(dir, "checkpoints.json"), []byte("{not json"), 0o640); err != nil {
		t.Fatal(err)
	}
	cp3, err := LoadCheckpoints(dir)
	if err == nil || cp3 == nil {
		t.Fatalf("corrupt file must yield a usable store plus an error, got %v", err)
	}
	if _, ok := cp3.Get("a"); ok {
		t.Error("corrupt checkpoints must not be used")
	}
}
