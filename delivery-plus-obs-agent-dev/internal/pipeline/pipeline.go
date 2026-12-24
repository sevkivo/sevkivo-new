// Package pipeline wires the stages together:
//
//	source (collect) -> parse -> normalize -> enrich -> redact -> queue
//	-> batch -> export (OTLP, with retry)
//
// Parse..redact run on the tailer goroutines, so only redacted records ever
// enter the queue.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/delivery-plus/obs-agent/internal/batch"
	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/enrich"
	"github.com/delivery-plus/obs-agent/internal/export"
	"github.com/delivery-plus/obs-agent/internal/health"
	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
	"github.com/delivery-plus/obs-agent/internal/normalize"
	"github.com/delivery-plus/obs-agent/internal/parse"
	"github.com/delivery-plus/obs-agent/internal/queue"
	"github.com/delivery-plus/obs-agent/internal/redact"
	"github.com/delivery-plus/obs-agent/internal/source"
)

// maxBatchBytes caps the estimated size of one export request. It stays well
// below the collector's 8 MiB request limit (see otel-collector.yaml): a 413 is
// treated as permanent, so an oversized batch would be dropped, not retried.
const maxBatchBytes = 4 << 20

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// processor runs the per-record stages. All stages are safe for concurrent use.
type processor struct {
	normalize *normalize.Normalizer
	enrich    *enrich.Enricher
	redact    *redact.Redactor
	queue     *queue.Queue

	parseErrors *metrics.Counter
	queueFull   *metrics.Counter
}

// Handle is the source.Emit callback. It returns false only when ctx ended
// while the record was waiting for queue space.
func (p *processor) Handle(ctx context.Context, raw model.Raw) bool {
	rec, err := parse.Docker(raw)
	if err != nil {
		p.parseErrors.Inc()
		return true
	}
	p.normalize.Apply(&rec)
	p.enrich.Apply(&rec)
	p.redact.Apply(&rec)

	switch err := p.queue.Push(ctx, rec); {
	case err == nil:
		return true
	case errors.Is(err, queue.ErrFull):
		p.queueFull.Inc()
		return true
	default:
		return false
	}
}

// delivery sends batches and keeps the export metrics.
type delivery struct {
	cfg     config.Config
	exp     *export.Exporter
	log     *slog.Logger
	sendCtx context.Context // cancelled only when the shutdown grace period ends

	exported   *metrics.Counter
	retries    *metrics.Counter
	reqOK      *metrics.Counter
	reqFailed  *metrics.Counter
	dropFailed *metrics.Counter
	dropStop   *metrics.Counter
	lastOK     *metrics.Gauge
}

func (d *delivery) flush(recs []model.Record) {
	n := int64(len(recs))
	err := export.Retry(d.sendCtx, d.cfg.Delivery,
		func() error { return d.exp.ExportLogs(d.sendCtx, recs) },
		func(attempt int, err error, wait time.Duration) {
			d.retries.Inc()
			d.log.Warn("export failed, will retry", "attempt", attempt, "wait", wait.String(), "err", err)
		})
	switch {
	case err == nil:
		d.exported.Add(n)
		d.reqOK.Inc()
		d.lastOK.Set(time.Now().Unix())
	case d.sendCtx.Err() != nil:
		d.reqFailed.Inc()
		d.dropStop.Add(n)
	default:
		d.reqFailed.Inc()
		d.dropFailed.Add(n)
		d.log.Error("batch dropped", "records", n, "err", err)
	}
}

// pushMetrics sends the agent's own metrics every MetricsInterval and once
// more when ctx ends. A failure is logged and skipped; the next push carries
// the current cumulative values anyway.
func (d *delivery) pushMetrics(ctx context.Context, reg *metrics.Registry, res map[string]string, start time.Time) {
	send := func(c context.Context) {
		c, cancel := context.WithTimeout(c, d.cfg.OTLP.Timeout)
		defer cancel()
		if err := d.exp.ExportMetrics(c, reg.Snapshot(), res, start); err != nil {
			d.log.Warn("metrics export failed", "err", err)
		}
	}
	tk := time.NewTicker(d.cfg.MetricsInterval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			send(context.Background())
			return
		case <-tk.C:
			send(ctx)
		}
	}
}

// Run starts the agent and blocks until ctx is cancelled and the shutdown
// sequence (stop reading, drain the queue within ShutdownTimeout, final
// metrics push) is complete.
func Run(ctx context.Context, cfg config.Config, log *slog.Logger, version string) error {
	start := time.Now()
	reg := metrics.New()

	exp, err := export.New(cfg.OTLP)
	if err != nil {
		return fmt.Errorf("exporter: %w", err)
	}
	defer exp.Close()
	if cfg.OTLP.Insecure {
		log.Warn("OTLP over plain HTTP: telemetry and the bearer token are sent unencrypted; development only")
	}
	if host, _, err := net.SplitHostPort(cfg.HTTPAddr); err != nil || !isLoopback(host) {
		log.Warn("health/metrics endpoint is not bound to loopback and has no authentication", "addr", cfg.HTTPAddr)
	}
	cps, err := source.LoadCheckpoints(cfg.StateDir)
	if err != nil {
		log.Warn("checkpoints", "err", err)
	}
	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	q := queue.New(cfg.Delivery.QueueSize, cfg.Delivery.QueuePolicy)
	queueDepth := reg.Gauge("obs_agent_queue_depth", "Records waiting in the in-memory queue.")
	reg.Gauge("obs_agent_queue_capacity", "Capacity of the in-memory queue.").Set(int64(q.Cap()))
	reg.AddCollector(func() { queueDepth.Set(int64(q.Len())) })

	// Counters are cached per rule: the callback runs on the per-record hot
	// path and Registry.Counter takes a lock and builds a label key.
	var redactCounters sync.Map // rule name -> *metrics.Counter
	redactor := redact.New(redact.Options{
		Emails: cfg.RedactEmails,
		OnRedaction: func(rule string, n int) {
			c, ok := redactCounters.Load(rule)
			if !ok {
				c, _ = redactCounters.LoadOrStore(rule,
					reg.Counter("obs_agent_redactions_total", "Redactions applied, by rule.", "rule", rule))
			}
			c.(*metrics.Counter).Add(int64(n))
		},
	})
	proc := &processor{
		normalize:   normalize.New(),
		enrich:      enrich.New(enrich.Config{Environment: cfg.Environment, HostName: cfg.HostName}),
		redact:      redactor,
		queue:       q,
		parseErrors: reg.Counter("obs_agent_records_dropped_total", "Records dropped before export, by reason.", "reason", "parse_error"),
		queueFull:   reg.Counter("obs_agent_records_dropped_total", "Records dropped before export, by reason.", "reason", "queue_full"),
	}

	// sendCtx outlives the signal context so a final flush can still run;
	// it is cancelled when the shutdown grace period ends.
	sendCtx, cancelSend := context.WithCancel(context.Background())
	defer cancelSend()
	const dropHelp = "Records dropped before export, by reason."
	d := &delivery{
		cfg:        cfg,
		exp:        exp,
		log:        log,
		sendCtx:    sendCtx,
		exported:   reg.Counter("obs_agent_records_exported_total", "Records accepted by the OTLP endpoint."),
		retries:    reg.Counter("obs_agent_export_retries_total", "Export attempts that failed and were retried."),
		reqOK:      reg.Counter("obs_agent_export_requests_total", "Export requests by result.", "result", "ok"),
		reqFailed:  reg.Counter("obs_agent_export_requests_total", "Export requests by result.", "result", "failed"),
		dropFailed: reg.Counter("obs_agent_records_dropped_total", dropHelp, "reason", "export_failed"),
		dropStop:   reg.Counter("obs_agent_records_dropped_total", dropHelp, "reason", "shutdown"),
		lastOK:     reg.Gauge("obs_agent_export_last_success_timestamp_seconds", "Unix time of the last successful log export."),
	}

	res := map[string]string{
		"service.name":           "obs-agent",
		"service.version":        version,
		"host.name":              cfg.HostName,
		"deployment.environment": cfg.Environment,
	}

	srv := health.New(reg)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	batchDone := make(chan struct{})
	go func() {
		defer close(batchDone)
		batch.RunLimited(q.C(), cfg.Delivery.BatchSize, maxBatchBytes, cfg.Delivery.BatchTimeout, d.flush)
	}()

	pushCtx, stopPush := context.WithCancel(context.Background())
	pushDone := make(chan struct{})
	go func() {
		defer close(pushDone)
		d.pushMetrics(pushCtx, reg, res, start)
	}()

	src := source.New(cfg, cps, proc.Handle, reg, log)
	srv.SetReady(true)
	log.Info("agent running", "http", ln.Addr().String())

	// Stop reading on ctx cancel; if the HTTP server dies, stop the agent.
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	var httpErr error // written only by the watcher goroutine, read after <-watchDone
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case err := <-serveErr:
			if err != nil {
				httpErr = err
				log.Error("http server stopped", "err", err)
			}
			cancelRun()
		case <-runCtx.Done():
		}
	}()
	src.Run(runCtx)
	cancelRun() // make sure the watcher exits, then wait for it (orders the httpErr access)
	<-watchDone

	// Shutdown: no more producers, so close and drain the queue.
	srv.SetReady(false)
	log.Info("shutting down: draining queue", "queued", q.Len(), "timeout", cfg.Delivery.ShutdownTimeout.String())
	q.Close()
	grace := time.AfterFunc(cfg.Delivery.ShutdownTimeout, cancelSend)
	<-batchDone
	grace.Stop()

	stopPush()
	<-pushDone

	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shCtx)
	log.Info("stopped")
	return httpErr
}
