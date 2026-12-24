package export

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
)

func rec(service, body string) model.Record {
	return model.Record{
		Timestamp:  time.Unix(10, 5),
		ObservedAt: time.Unix(11, 0),
		Severity:   model.SeverityWarn,
		Body:       body,
		TraceID:    "0af7651916cd43dd8448eb211c80319c",
		Attributes: map[string]string{"k": "v"},
		Resource:   map[string]string{"service.name": service},
	}
}

func TestEncodeLogsGroupsByResource(t *testing.T) {
	b, err := EncodeLogs([]model.Record{rec("a", "1"), rec("b", "2"), rec("a", "3")})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ResourceLogs []struct {
			Resource struct {
				Attributes []struct {
					Key string `json:"key"`
				} `json:"attributes"`
			} `json:"resource"`
			ScopeLogs []struct {
				LogRecords []map[string]any `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.ResourceLogs) != 2 {
		t.Fatalf("resources = %d, want 2", len(got.ResourceLogs))
	}
	first := got.ResourceLogs[0].ScopeLogs[0].LogRecords
	if len(first) != 2 {
		t.Fatalf("records for service a = %d, want 2", len(first))
	}
	lr := first[0]
	if lr["timeUnixNano"] != "10000000005" {
		t.Errorf("timeUnixNano = %v (must be a string)", lr["timeUnixNano"])
	}
	if lr["severityNumber"] != float64(13) || lr["severityText"] != "WARN" {
		t.Errorf("severity = %v/%v", lr["severityNumber"], lr["severityText"])
	}
	if lr["traceId"] != "0af7651916cd43dd8448eb211c80319c" {
		t.Errorf("traceId = %v", lr["traceId"])
	}
	if _, has := lr["spanId"]; has {
		t.Error("empty spanId must be omitted")
	}
}

func TestEncodeMetrics(t *testing.T) {
	r := metrics.New()
	r.Counter("drop_total", "", "reason", "a").Add(2)
	r.Counter("drop_total", "", "reason", "b").Add(3)
	r.Gauge("depth", "").Set(9)
	b, err := EncodeMetrics(r.Snapshot(), map[string]string{"service.name": "obs-agent"}, time.Unix(1, 0), time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ResourceMetrics []struct {
			ScopeMetrics []struct {
				Metrics []struct {
					Name string `json:"name"`
					Sum  *struct {
						DataPoints []map[string]any `json:"dataPoints"`
					} `json:"sum"`
					Gauge *struct {
						DataPoints []map[string]any `json:"dataPoints"`
					} `json:"gauge"`
				} `json:"metrics"`
			} `json:"scopeMetrics"`
		} `json:"resourceMetrics"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	ms := got.ResourceMetrics[0].ScopeMetrics[0].Metrics
	if len(ms) != 2 {
		t.Fatalf("metrics = %d, want 2 (depth, drop_total)", len(ms))
	}
	if ms[0].Name != "depth" || ms[0].Gauge == nil || ms[0].Gauge.DataPoints[0]["asInt"] != "9" {
		t.Errorf("gauge wrong: %+v", ms[0])
	}
	if ms[1].Name != "drop_total" || ms[1].Sum == nil || len(ms[1].Sum.DataPoints) != 2 {
		t.Errorf("counter should have one point per label set: %+v", ms[1])
	}
}

func testCfg(url string) config.OTLP {
	return config.OTLP{Endpoint: url, Insecure: true, Gzip: true, Timeout: 2 * time.Second}
}

func TestExportLogsSendsAuthGzipAndPath(t *testing.T) {
	var path, auth, enc, ctype string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth, enc, ctype = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Encoding"), r.Header.Get("Content-Type")
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Errorf("gzip: %v", err)
			return
		}
		body, _ = io.ReadAll(zr)
	}))
	defer srv.Close()

	tokFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokFile, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := testCfg(srv.URL + "/")
	cfg.TokenFile = tokFile
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ExportLogs(context.Background(), []model.Record{rec("a", "hello")}); err != nil {
		t.Fatal(err)
	}
	if path != "/v1/logs" || auth != "Bearer s3cret" || enc != "gzip" || ctype != "application/json" {
		t.Errorf("path=%q auth=%q enc=%q ctype=%q", path, auth, enc, ctype)
	}
	if !json.Valid(body) {
		t.Errorf("body is not valid JSON: %s", body)
	}
}

func TestTokenFileIsReloadedWhenItChanges(t *testing.T) {
	f := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(f, []byte("one"), 0o600)
	ts := tokenSource{file: f}
	if v, _ := ts.get(); v != "one" {
		t.Fatalf("token = %q", v)
	}
	_ = os.WriteFile(f, []byte("two"), 0o600)
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(f, future, future)
	if v, _ := ts.get(); v != "two" {
		t.Errorf("token after rotation = %q", v)
	}
}

func fastRetry() config.Delivery {
	return config.Delivery{RetryInitial: time.Millisecond, RetryMaxBackoff: 5 * time.Millisecond}
}

func TestRetryUntilSuccess(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	e, _ := New(testCfg(srv.URL))
	retries := 0
	err := Retry(context.Background(), fastRetry(),
		func() error { return e.ExportLogs(context.Background(), []model.Record{rec("a", "x")}) },
		func(int, error, time.Duration) { retries++ })
	if err != nil || calls.Load() != 3 || retries != 2 {
		t.Errorf("err=%v calls=%d retries=%d", err, calls.Load(), retries)
	}
}

func TestPermanentErrorIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	e, _ := New(testCfg(srv.URL))
	err := Retry(context.Background(), fastRetry(),
		func() error { return e.ExportLogs(context.Background(), []model.Record{rec("a", "x")}) }, nil)
	if err == nil || !IsPermanent(err) || calls.Load() != 1 {
		t.Errorf("err=%v calls=%d", err, calls.Load())
	}
}

func TestRetryMaxAndContext(t *testing.T) {
	boom := &StatusError{Code: 503}
	p := fastRetry()
	p.RetryMax = 2
	var calls int
	err := Retry(context.Background(), p, func() error { calls++; return boom }, nil)
	if err == nil || calls != 3 {
		t.Errorf("err=%v calls=%d (want first attempt + 2 retries)", err, calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.RetryMax = 0
	done := make(chan error, 1)
	go func() { done <- Retry(ctx, p, func() error { return boom }, nil) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected the last error")
		}
	case <-time.After(time.Second):
		t.Fatal("Retry ignored context cancellation")
	}
}

func TestStatusClassification(t *testing.T) {
	for code, perm := range map[int]bool{400: true, 413: true, 401: false, 403: false, 408: false, 429: false, 500: false, 503: false} {
		if got := (&StatusError{Code: code}).Permanent(); got != perm {
			t.Errorf("%d permanent = %v, want %v", code, got, perm)
		}
	}
}
