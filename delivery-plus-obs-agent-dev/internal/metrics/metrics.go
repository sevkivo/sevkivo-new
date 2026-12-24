// Package metrics is a tiny in-process metrics registry for the agent's own
// health metrics. It renders the Prometheus text format (for the local
// /metrics endpoint) and exposes snapshots that the exporter pushes over OTLP.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

type Kind int

const (
	KindCounter Kind = iota
	KindGauge
)

// Counter is a monotonically increasing value.
type Counter struct{ v atomic.Int64 }

func (c *Counter) Inc() { c.v.Add(1) }

// Add ignores non-positive values so a counter can never go backwards.
func (c *Counter) Add(n int64) {
	if n > 0 {
		c.v.Add(n)
	}
}
func (c *Counter) Value() int64 { return c.v.Load() }

// Gauge is a value that can go up and down.
type Gauge struct{ v atomic.Int64 }

func (g *Gauge) Set(n int64)  { g.v.Store(n) }
func (g *Gauge) Value() int64 { return g.v.Load() }

// Sample is a point-in-time reading of one series.
type Sample struct {
	Name   string
	Help   string
	Kind   Kind
	Labels map[string]string
	Value  int64
}

type series struct {
	name, help string
	kind       Kind
	labels     map[string]string
	key        string
	counter    *Counter
	gauge      *Gauge
}

// Registry is safe for concurrent use.
type Registry struct {
	mu         sync.Mutex
	series     map[string]*series
	collectors []func()
}

func New() *Registry { return &Registry{series: make(map[string]*series)} }

// Counter returns the counter for name and the given label key/value pairs,
// creating it on first use. A trailing unpaired label is ignored.
func (r *Registry) Counter(name, help string, labels ...string) *Counter {
	return r.get(name, help, KindCounter, labels).counter
}

// Gauge is like Counter, for gauges.
func (r *Registry) Gauge(name, help string, labels ...string) *Gauge {
	return r.get(name, help, KindGauge, labels).gauge
}

// AddCollector registers a function that runs before every Snapshot, so
// gauges that mirror external state (queue depth) are fresh when read.
func (r *Registry) AddCollector(f func()) {
	r.mu.Lock()
	r.collectors = append(r.collectors, f)
	r.mu.Unlock()
}

func (r *Registry) get(name, help string, kind Kind, kv []string) *series {
	lbl := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		lbl[kv[i]] = kv[i+1]
	}
	key := seriesKey(name, lbl)

	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.series[key]; ok {
		if s.kind != kind {
			panic("metrics: " + name + " registered as both counter and gauge")
		}
		return s
	}
	s := &series{name: name, help: help, kind: kind, labels: lbl, key: key}
	if kind == KindCounter {
		s.counter = &Counter{}
	} else {
		s.gauge = &Gauge{}
	}
	r.series[key] = s
	return s
}

func seriesKey(name string, labels map[string]string) string {
	if len(labels) == 0 {
		return name
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s=%q", k, labels[k])
	}
	b.WriteByte('}')
	return b.String()
}

// Snapshot returns all series sorted by name, then labels. Series of the
// same name are always adjacent.
func (r *Registry) Snapshot() []Sample {
	r.mu.Lock()
	cols := append([]func(){}, r.collectors...)
	r.mu.Unlock()
	for _, f := range cols {
		f()
	}

	r.mu.Lock()
	all := make([]*series, 0, len(r.series))
	for _, s := range r.series {
		all = append(all, s)
	}
	r.mu.Unlock()

	sort.Slice(all, func(i, j int) bool {
		if all[i].name != all[j].name {
			return all[i].name < all[j].name
		}
		return all[i].key < all[j].key
	})
	out := make([]Sample, 0, len(all))
	for _, s := range all {
		smp := Sample{Name: s.name, Help: s.help, Kind: s.kind, Labels: s.labels}
		if s.kind == KindCounter {
			smp.Value = s.counter.Value()
		} else {
			smp.Value = s.gauge.Value()
		}
		out = append(out, smp)
	}
	return out
}

// WritePrometheus renders the registry in the Prometheus text format.
func (r *Registry) WritePrometheus(w io.Writer) error {
	last := ""
	for _, s := range r.Snapshot() {
		if s.Name != last {
			last = s.Name
			typ := "counter"
			if s.Kind == KindGauge {
				typ = "gauge"
			}
			if s.Help != "" {
				if _, err := fmt.Fprintf(w, "# HELP %s %s\n", s.Name, s.Help); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(w, "# TYPE %s %s\n", s.Name, typ); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "%s%s %d\n", s.Name, promLabels(s.Labels), s.Value); err != nil {
			return err
		}
	}
	return nil
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func promLabels(l map[string]string) string {
	if len(l) == 0 {
		return ""
	}
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteString(`="`)
		b.WriteString(labelEscaper.Replace(l[k]))
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}
