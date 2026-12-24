package pipeline

// Added during verification (see VERIFICATION_REPORT.md). Written without a Go
// toolchain; not compiled or run yet.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/enrich"
	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
	"github.com/delivery-plus/obs-agent/internal/normalize"
	"github.com/delivery-plus/obs-agent/internal/parse"
	"github.com/delivery-plus/obs-agent/internal/queue"
	"github.com/delivery-plus/obs-agent/internal/redact"
)

const dockerLineJSON = `{"log":"{\"level\":\"info\",\"msg\":\"hi\"}\n","stream":"stdout","time":"2024-05-01T10:00:00Z"}`

func newTestProcessor(size int, policy string) (*processor, *metrics.Registry) {
	reg := metrics.New()
	return &processor{
		normalize:   normalize.New(),
		enrich:      enrich.New(enrich.Config{Environment: "test", HostName: "h"}),
		redact:      redact.New(redact.Options{Emails: true}),
		queue:       queue.New(size, policy),
		parseErrors: reg.Counter("obs_agent_records_dropped_total", "", "reason", "parse_error"),
		queueFull:   reg.Counter("obs_agent_records_dropped_total", "", "reason", "queue_full"),
	}, reg
}

func TestQueueFullDropsAreCountedAndNeverBlock(t *testing.T) {
	p, _ := newTestProcessor(1, queue.PolicyDropNewest)
	raw := model.Raw{Line: []byte(dockerLineJSON), ObservedAt: time.Now()}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 5; i++ {
			if !p.Handle(context.Background(), raw) {
				t.Error("Handle must return true when the record was dropped by policy")
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("drop_newest blocked the producer")
	}
	if got := p.queueFull.Value(); got != 4 {
		t.Errorf("queue_full drops = %d, want 4 (1 queued, 4 dropped)", got)
	}
	if p.queue.Len() != 1 {
		t.Errorf("queue length = %d, want 1", p.queue.Len())
	}
}

func TestBlockPolicyStopsWhenContextEnds(t *testing.T) {
	p, _ := newTestProcessor(1, queue.PolicyBlock)
	raw := model.Raw{Line: []byte(dockerLineJSON), ObservedAt: time.Now()}
	if !p.Handle(context.Background(), raw) {
		t.Fatal("first record should be queued")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if p.Handle(ctx, raw) {
		t.Error("Handle must return false when ctx ends while waiting for space")
	}
	if p.queueFull.Value() != 0 {
		t.Error("a blocked-then-cancelled record is not a policy drop")
	}
}

func TestParseErrorIsCounted(t *testing.T) {
	p, _ := newTestProcessor(4, queue.PolicyBlock)
	if !p.Handle(context.Background(), model.Raw{Line: []byte("not json")}) {
		t.Error("a parse error must not stop the tailer")
	}
	if p.parseErrors.Value() != 1 || p.queue.Len() != 0 {
		t.Errorf("parse errors=%d queued=%d", p.parseErrors.Value(), p.queue.Len())
	}
}

func TestIsLoopback(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "localhost": true,
		"0.0.0.0": false, "": false, "10.1.2.3": false, "example.com": false,
	} {
		if got := isLoopback(host); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", host, got, want)
		}
	}
}

// writeContainer creates a fake Docker containers directory with one log line.
func writeContainer(t *testing.T, root string) {
	t.Helper()
	id := strings.Repeat("b", 64)
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgJSON := `{"Name":"/shop-orders-1","Config":{"Image":"orders:1","Labels":{"com.docker.compose.service":"orders"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.v2.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+"-json.log"), []byte(dockerLineJSON+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// With a backend that never answers, shutdown must still finish: the drain is
// bounded by OBS_SHUTDOWN_TIMEOUT and the final metrics push by OBS_EXPORT_TIMEOUT.
func TestShutdownIsBoundedWhenBackendHangs(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	root := t.TempDir()
	writeContainer(t, root)
	cfg, err := config.Load(func(k string) string {
		return map[string]string{
			"OBS_OTLP_ENDPOINT":    srv.URL,
			"OBS_OTLP_INSECURE":    "true",
			"OBS_LOG_ROOT":         root,
			"OBS_START_AT":         "beginning",
			"OBS_STATE_DIR":        t.TempDir(),
			"OBS_HTTP_ADDR":        "127.0.0.1:0",
			"OBS_BATCH_TIMEOUT":    "20ms",
			"OBS_POLL_INTERVAL":    "10ms",
			"OBS_SHUTDOWN_TIMEOUT": "300ms",
			"OBS_EXPORT_TIMEOUT":   "400ms",
			"OBS_RETRY_INITIAL":    "10ms",
		}[k]
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	}()

	deadline := time.Now().Add(5 * time.Second)
	for hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() == 0 {
		cancel()
		t.Fatal("the agent never tried to export")
	}

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("shutdown did not finish with an unresponsive backend")
	}
	t.Logf("shutdown took %v", time.Since(start))
}

func BenchmarkPerRecord(b *testing.B) {
	meta := map[string]string{
		"container.id":         "abcdef012345",
		"container.name":       "shop-orders-1",
		"container.image.name": "orders:1.4.2",
		"service.name":         "orders",
		"service.namespace":    "shop",
	}
	lines := map[string]string{
		"json_clean":   `{"log":"{\"level\":\"info\",\"msg\":\"order processed\",\"order_id\":42,\"duration_ms\":12.5,\"user\":\"bob\"}\n","stream":"stdout","time":"2024-05-01T10:00:00.123456789Z"}`,
		"json_secrets": `{"log":"{\"level\":\"warn\",\"msg\":\"login failed password=hunter2\",\"user_email\":\"jane@example.com\",\"password\":\"hunter2\"}\n","stream":"stdout","time":"2024-05-01T10:00:00.123456789Z"}`,
		"plain_text":   `{"log":"2024/05/01 10:00:00 INFO handled GET /api/orders/42 status=200 took=3ms\n","stream":"stderr","time":"2024-05-01T10:00:00.123456789Z"}`,
	}
	n, e, r := normalize.New(), enrich.New(enrich.Config{Environment: "prod", HostName: "host-1"}), redact.New(redact.Options{Emails: true})
	for name, line := range lines {
		raw := model.Raw{Line: []byte(line), ObservedAt: time.Now(), Meta: meta}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				rec, err := parse.Docker(raw)
				if err != nil {
					b.Fatal(err)
				}
				n.Apply(&rec)
				e.Apply(&rec)
				r.Apply(&rec)
			}
		})
	}
}
