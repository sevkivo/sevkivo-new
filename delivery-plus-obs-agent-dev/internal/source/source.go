// Package source reads Docker json-file logs from a read-only mount of the
// Docker containers directory. It needs no access to the Docker socket.
package source

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/metrics"
)

// Source discovers containers and runs one tailer per log file.
type Source struct {
	cfg  config.Config
	cp   *Checkpoints
	emit Emit
	log  *slog.Logger

	files     *metrics.Gauge
	linesRead *metrics.Counter
	tooLong   *metrics.Counter
}

func New(cfg config.Config, cp *Checkpoints, emit Emit, reg *metrics.Registry, log *slog.Logger) *Source {
	return &Source{
		cfg:       cfg,
		cp:        cp,
		emit:      emit,
		log:       log,
		files:     reg.Gauge("obs_agent_tailed_files", "Container log files currently being tailed."),
		linesRead: reg.Counter("obs_agent_log_lines_read_total", "Log lines read from container log files."),
		tooLong:   reg.Counter("obs_agent_records_dropped_total", "Records dropped before export, by reason.", "reason", "line_too_long"),
	}
}

type handle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Run blocks until ctx is cancelled and every tailer has stopped. Container
// directories are rescanned every ScanInterval. Containers present at the
// first scan start at cfg.StartAt (unless a checkpoint exists); containers
// that appear later are read from their first line.
func (s *Source) Run(ctx context.Context) {
	var wg sync.WaitGroup
	active := make(map[string]*handle)
	first := true

	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		tk := time.NewTicker(s.cfg.CheckpointInterval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				if err := s.cp.Flush(); err != nil {
					s.log.Error("checkpoint flush failed", "err", err)
				}
			}
		}
	}()

	scan := func() {
		cs, err := discover(s.cfg.LogRoot)
		if err != nil {
			s.log.Warn("cannot scan log root", "root", s.cfg.LogRoot, "err", err)
			return
		}
		seen := make(map[string]bool, len(cs))
		for _, c := range cs {
			seen[c.ID] = true
			if _, ok := active[c.ID]; ok || !s.allowed(c) {
				continue
			}
			startAt := "beginning"
			if first {
				startAt = s.cfg.StartAt
			}
			t := &tailer{
				c:            c,
				startAt:      startAt,
				pollInterval: s.cfg.PollInterval,
				maxLine:      s.cfg.MaxLineBytes,
				cp:           s.cp,
				emit:         s.emit,
				log:          s.log,
				linesRead:    s.linesRead,
				tooLong:      s.tooLong,
			}
			tctx, cancel := context.WithCancel(ctx)
			h := &handle{cancel: cancel, done: make(chan struct{})}
			active[c.ID] = h
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer close(h.done)
				t.run(tctx)
			}()
			s.log.Info("tailing container", "container", c.Name, "service", c.Service, "id", c.Meta["container.id"])
		}
		for id, h := range active {
			if !seen[id] { // container directory is gone
				h.cancel()
				<-h.done
				delete(active, id)
				s.cp.Delete(id)
				s.log.Info("container removed, stopped tailing", "id", id)
			}
		}
		first = false
		s.files.Set(int64(len(active)))
	}

	scan()
	tk := time.NewTicker(s.cfg.ScanInterval)
	defer tk.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-tk.C:
			scan()
		}
	}

	wg.Wait()
	<-flushDone
	if err := s.cp.Flush(); err != nil {
		s.log.Error("final checkpoint flush failed", "err", err)
	}
}

// allowed applies the include/exclude lists, matching either the compose
// service name or the container name. Exclusion wins.
func (s *Source) allowed(c container) bool {
	matches := func(list []string) bool {
		for _, want := range list {
			if want != "" && (want == c.Service || want == c.Name) {
				return true
			}
		}
		return false
	}
	if matches(s.cfg.ExcludeServices) {
		return false
	}
	return len(s.cfg.IncludeServices) == 0 || matches(s.cfg.IncludeServices)
}
