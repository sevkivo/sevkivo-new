package export

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
)

// ScopeName identifies the agent as the instrumentation scope in OTLP payloads.
const ScopeName = "delivery-plus/obs-agent"

// OTLP/HTTP JSON encoding (https://opentelemetry.io/docs/specs/otlp/#json-protobuf-encoding):
// 64-bit integers are strings; trace and span IDs are hex strings.

type anyValue struct {
	StringValue string `json:"stringValue"`
}

type kv struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

type resource struct {
	Attributes []kv `json:"attributes"`
}

type scope struct {
	Name string `json:"name"`
}

type logsRequest struct {
	ResourceLogs []resourceLogs `json:"resourceLogs"`
}

type resourceLogs struct {
	Resource  resource    `json:"resource"`
	ScopeLogs []scopeLogs `json:"scopeLogs"`
}

type scopeLogs struct {
	Scope      scope       `json:"scope"`
	LogRecords []logRecord `json:"logRecords"`
}

type logRecord struct {
	TimeUnixNano         string   `json:"timeUnixNano"`
	ObservedTimeUnixNano string   `json:"observedTimeUnixNano"`
	SeverityNumber       int      `json:"severityNumber,omitempty"`
	SeverityText         string   `json:"severityText,omitempty"`
	Body                 anyValue `json:"body"`
	Attributes           []kv     `json:"attributes,omitempty"`
	TraceID              string   `json:"traceId,omitempty"`
	SpanID               string   `json:"spanId,omitempty"`
}

// EncodeLogs builds an ExportLogsServiceRequest. Records are grouped by
// resource so each distinct resource appears once.
func EncodeLogs(recs []model.Record) ([]byte, error) {
	idx := make(map[string]int)
	req := logsRequest{ResourceLogs: []resourceLogs{}}
	for i := range recs {
		r := &recs[i]
		key := resourceKey(r.Resource)
		j, ok := idx[key]
		if !ok {
			j = len(req.ResourceLogs)
			idx[key] = j
			req.ResourceLogs = append(req.ResourceLogs, resourceLogs{
				Resource:  resource{Attributes: attrs(r.Resource)},
				ScopeLogs: []scopeLogs{{Scope: scope{Name: ScopeName}}},
			})
		}
		sl := &req.ResourceLogs[j].ScopeLogs[0]
		sl.LogRecords = append(sl.LogRecords, logRecord{
			TimeUnixNano:         nanos(r.Timestamp),
			ObservedTimeUnixNano: nanos(r.ObservedAt),
			SeverityNumber:       int(r.Severity),
			SeverityText:         r.Severity.Text(),
			Body:                 anyValue{StringValue: r.Body},
			Attributes:           attrs(r.Attributes),
			TraceID:              r.TraceID,
			SpanID:               r.SpanID,
		})
	}
	return json.Marshal(req)
}

type metricsRequest struct {
	ResourceMetrics []resourceMetrics `json:"resourceMetrics"`
}

type resourceMetrics struct {
	Resource     resource       `json:"resource"`
	ScopeMetrics []scopeMetrics `json:"scopeMetrics"`
}

type scopeMetrics struct {
	Scope   scope    `json:"scope"`
	Metrics []metric `json:"metrics"`
}

type metric struct {
	Name  string `json:"name"`
	Sum   *sum   `json:"sum,omitempty"`
	Gauge *gauge `json:"gauge,omitempty"`
}

type sum struct {
	DataPoints             []numberPoint `json:"dataPoints"`
	AggregationTemporality int           `json:"aggregationTemporality"` // 2 = cumulative
	IsMonotonic            bool          `json:"isMonotonic"`
}

type gauge struct {
	DataPoints []numberPoint `json:"dataPoints"`
}

type numberPoint struct {
	Attributes        []kv   `json:"attributes,omitempty"`
	StartTimeUnixNano string `json:"startTimeUnixNano,omitempty"`
	TimeUnixNano      string `json:"timeUnixNano"`
	AsInt             string `json:"asInt"`
}

// EncodeMetrics builds an ExportMetricsServiceRequest from registry samples.
// Counters are cumulative sums starting at start. samples must be grouped by
// name, which metrics.Registry.Snapshot guarantees.
func EncodeMetrics(samples []metrics.Sample, res map[string]string, start, now time.Time) ([]byte, error) {
	sm := scopeMetrics{Scope: scope{Name: ScopeName}, Metrics: []metric{}}
	for _, s := range samples {
		pt := numberPoint{
			Attributes:   attrs(s.Labels),
			TimeUnixNano: nanos(now),
			AsInt:        strconv.FormatInt(s.Value, 10),
		}
		last := len(sm.Metrics) - 1
		if last < 0 || sm.Metrics[last].Name != s.Name {
			m := metric{Name: s.Name}
			if s.Kind == metrics.KindCounter {
				m.Sum = &sum{AggregationTemporality: 2, IsMonotonic: true}
			} else {
				m.Gauge = &gauge{}
			}
			sm.Metrics = append(sm.Metrics, m)
			last = len(sm.Metrics) - 1
		}
		m := &sm.Metrics[last]
		if m.Sum != nil {
			pt.StartTimeUnixNano = nanos(start)
			m.Sum.DataPoints = append(m.Sum.DataPoints, pt)
		} else {
			m.Gauge.DataPoints = append(m.Gauge.DataPoints, pt)
		}
	}
	return json.Marshal(metricsRequest{ResourceMetrics: []resourceMetrics{{
		Resource:     resource{Attributes: attrs(res)},
		ScopeMetrics: []scopeMetrics{sm},
	}}})
}

func nanos(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	return strconv.FormatInt(t.UnixNano(), 10)
}

// attrs returns the map as a key-sorted attribute list (stable output).
func attrs(m map[string]string) []kv {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]kv, 0, len(keys))
	for _, k := range keys {
		out = append(out, kv{Key: k, Value: anyValue{StringValue: m[k]}})
	}
	return out
}

func resourceKey(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(m[k])
		b.WriteByte(0)
	}
	return b.String()
}
