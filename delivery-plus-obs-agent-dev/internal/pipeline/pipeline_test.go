package pipeline

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
)

func TestEndToEndRedactsAndExports(t *testing.T) {
	var mu sync.Mutex
	var logBodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return
		}
		b, _ := io.ReadAll(zr)
		if r.URL.Path == "/v1/logs" {
			mu.Lock()
			logBodies = append(logBodies, string(b))
			mu.Unlock()
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	id := strings.Repeat("a", 64)
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgJSON := `{"Name":"/shop-orders-1","Config":{"Image":"orders:1","Labels":{"com.docker.compose.service":"orders"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.v2.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	line := `{"log":"{\"level\":\"error\",\"msg\":\"payment failed\",\"password\":\"hunter2\",\"user\":\"a@b.com\"}\n","stream":"stdout","time":"2024-05-01T10:00:00Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, id+"-json.log"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(func(k string) string {
		return map[string]string{
			"OBS_OTLP_ENDPOINT": srv.URL,
			"OBS_OTLP_INSECURE": "true",
			"OBS_LOG_ROOT":      root,
			"OBS_START_AT":      "beginning",
			"OBS_STATE_DIR":     t.TempDir(),
			"OBS_HTTP_ADDR":     "127.0.0.1:0",
			"OBS_BATCH_TIMEOUT": "50ms",
			"OBS_POLL_INTERVAL": "10ms",
			"OBS_ENVIRONMENT":   "test",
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
	var body string
	for time.Now().Before(deadline) {
		mu.Lock()
		if len(logBodies) > 0 {
			body = logBodies[0]
		}
		mu.Unlock()
		if body != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not shut down")
	}

	if body == "" {
		t.Fatal("no logs reached the OTLP endpoint")
	}
	if strings.Contains(body, "hunter2") || strings.Contains(body, "a@b.com") {
		t.Errorf("secret or e-mail leaked in exported payload: %s", body)
	}
	for _, want := range []string{"payment failed", "REDACTED", "orders", "\"severityText\":\"ERROR\"", "test"} {
		if !strings.Contains(body, want) {
			t.Errorf("payload missing %q: %s", want, body)
		}
	}
	if !json.Valid([]byte(body)) {
		t.Error("payload is not valid JSON")
	}
}
