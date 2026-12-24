package investigator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
	"github.com/delivery-plus/obs-agent/internal/redact"
)

const (
	maxSourceResponse = 2 << 20
	maxLogRecords     = 200
	maxMetricSeries   = 100
)

type sources struct {
	cfg    Config
	client *http.Client
	scrub  *redact.Redactor
}

func newSources(cfg Config) *sources {
	return &sources{
		cfg: cfg,
		client: &http.Client{
			Timeout:       cfg.DataTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		scrub: redact.New(redact.Options{Emails: true}),
	}
}

func (s *sources) CloseIdleConnections() { s.client.CloseIdleConnections() }

func (s *sources) QueryLogs(ctx context.Context, in Incident) ([]Evidence, []string, error) {
	selector := `{service_name=` + strconv.Quote(in.ServiceName) + `}`
	query := selector
	if in.Environment != "" {
		query += ` | deployment_environment=` + strconv.Quote(in.Environment)
	}
	if in.HostName != "" {
		query += ` | host_name=` + strconv.Quote(in.HostName)
	}
	if in.TraceID != "" {
		query += ` | trace_id=` + strconv.Quote(in.TraceID)
	}
	if in.RequestID != "" {
		query += ` |= ` + strconv.Quote(in.RequestID)
	}

	u, err := url.Parse(s.cfg.LokiURL + "/loki/api/v1/query_range")
	if err != nil {
		return nil, nil, fmt.Errorf("configure Loki query: %w", err)
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("start", strconv.FormatInt(in.StartTime.UnixNano(), 10))
	q.Set("end", strconv.FormatInt(in.EndTime.UnixNano(), 10))
	q.Set("limit", strconv.Itoa(maxLogRecords))
	q.Set("direction", "BACKWARD")
	u.RawQuery = q.Encode()

	body, err := s.get(ctx, u.String())
	if err != nil {
		return nil, nil, fmt.Errorf("Loki query failed: %w", err)
	}
	var response struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Stream map[string]string   `json:"stream"`
				Values [][]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, nil, errors.New("Loki returned malformed JSON")
	}
	if response.Status != "success" {
		return nil, nil, errors.New("Loki query was not successful")
	}

	evidence := make([]Evidence, 0, maxLogRecords)
	seen := make(map[string]int)
	for _, stream := range response.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) < 2 || len(evidence) >= maxLogRecords {
				continue
			}
			var nanos, line string
			if json.Unmarshal(pair[0], &nanos) != nil || json.Unmarshal(pair[1], &line) != nil {
				continue
			}
			ns, err := strconv.ParseInt(nanos, 10, 64)
			if err != nil {
				continue
			}
			rec := model.Record{
				Body:       line,
				Attributes: map[string]string{},
				Resource:   clone(stream.Stream),
			}
			s.scrub.Apply(&rec)
			key := strings.ToLower(strings.TrimSpace(rec.Body))
			if key == "" {
				continue
			}
			if index, exists := seen[key]; exists {
				prior := &evidence[index]
				occurrences, _ := strconv.Atoi(prior.Fields["occurrences"])
				prior.Fields["occurrences"] = strconv.Itoa(occurrences + 1)
				current := time.Unix(0, ns).UTC()
				if prior.Timestamp.After(current) {
					prior.Timestamp = current
					prior.Fields["first_seen"] = current.Format(time.RFC3339Nano)
				}
				latest, _ := time.Parse(time.RFC3339Nano, prior.Fields["last_seen"])
				if current.After(latest) {
					prior.Fields["last_seen"] = current.Format(time.RFC3339Nano)
				}
				continue
			}
			fields := rec.Resource
			fields["occurrences"] = "1"
			fields["first_seen"] = time.Unix(0, ns).UTC().Format(time.RFC3339Nano)
			fields["last_seen"] = fields["first_seen"]
			seen[key] = len(evidence)
			evidence = append(evidence, Evidence{
				ID:        fmt.Sprintf("log-%03d", len(evidence)+1),
				Source:    "loki",
				Timestamp: time.Unix(0, ns).UTC(),
				Statement: truncate(rec.Body, 2048),
				Fields:    fields,
			})
		}
	}
	if len(evidence) == 0 {
		return nil, []string{"Loki returned no matching log records for the selected service and time window."}, nil
	}
	return evidence, nil, nil
}

func (s *sources) QueryMetrics(ctx context.Context, in Incident) ([]Evidence, []string, error) {
	// These names are the agent metrics actually registered in internal/pipeline
	// and used by the bundled dashboard and alerts. Application request/latency
	// metrics are not currently emitted by this repository.
	names := []string{
		"obs_agent_records_exported_total",
		"obs_agent_records_dropped_total",
		"obs_agent_export_last_success_timestamp_seconds",
		"obs_agent_queue_depth",
		"obs_agent_queue_capacity",
		"obs_agent_export_retries_total",
	}
	window := in.EndTime.Sub(in.StartTime)
	stepSeconds := int64(window.Seconds() / 30)
	if stepSeconds < 1 {
		stepSeconds = 1
	}
	if stepSeconds > 720 {
		stepSeconds = 720
	}
	step := strconv.FormatInt(stepSeconds, 10) + "s"
	evidence := make([]Evidence, 0, maxMetricSeries)
	var gaps []string
	hadQueryFailure := false
	for _, name := range names {
		q := url.Values{}
		q.Set("query", name)
		q.Set("start", strconv.FormatInt(in.StartTime.Unix(), 10))
		q.Set("end", strconv.FormatInt(in.EndTime.Unix(), 10))
		q.Set("step", step)
		body, err := s.get(ctx, s.cfg.PrometheusURL+"/api/v1/query_range?"+q.Encode())
		if err != nil {
			hadQueryFailure = true
			gaps = append(gaps, "Prometheus query for "+name+" failed.")
			continue
		}
		var response struct {
			Status string `json:"status"`
			Data   struct {
				Result []struct {
					Metric map[string]string   `json:"metric"`
					Values [][]json.RawMessage `json:"values"`
				} `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &response); err != nil || response.Status != "success" {
			hadQueryFailure = true
			gaps = append(gaps, "Prometheus returned an invalid result for "+name+".")
			continue
		}
		if len(response.Data.Result) == 0 {
			gaps = append(gaps, "Prometheus metric "+name+" was not available in the incident window.")
			continue
		}
		for _, series := range response.Data.Result {
			if len(evidence) >= maxMetricSeries {
				gaps = append(gaps, "Prometheus evidence was capped at 100 metric series.")
				break
			}
			if in.HostName != "" && series.Metric["host_name"] != "" && series.Metric["host_name"] != in.HostName {
				continue
			}
			points := make([]string, 0, min(len(series.Values), 30))
			var firstTime, lastTime string
			var firstValue, lastValue float64
			for _, point := range series.Values {
				if len(point) != 2 {
					continue
				}
				var ts, value json.Number
				if json.Unmarshal(point[0], &ts) != nil || json.Unmarshal(point[1], &value) != nil {
					continue
				}
				valueNumber, err := strconv.ParseFloat(value.String(), 64)
				if err != nil {
					continue
				}
				if len(points) == 0 {
					firstTime, firstValue = ts.String(), valueNumber
				}
				lastTime, lastValue = ts.String(), valueNumber
				points = append(points, ts.String()+"="+value.String())
				if len(points) >= 30 {
					break
				}
			}
			if len(points) == 0 {
				continue
			}
			labels, _ := json.Marshal(series.Metric)
			change := lastValue - firstValue
			evidence = append(evidence, Evidence{
				ID:        fmt.Sprintf("metric-%03d", len(evidence)+1),
				Source:    "prometheus",
				Timestamp: in.EndTime,
				Statement: fmt.Sprintf("%s sampled from %s=%s to %s=%s (change=%g; %d samples).",
					name, firstTime, strconv.FormatFloat(firstValue, 'g', -1, 64),
					lastTime, strconv.FormatFloat(lastValue, 'g', -1, 64), change, len(points)),
				Fields: map[string]string{
					"metric": name, "labels": string(labels), "series_start": firstTime,
					"series_end": lastTime, "change": strconv.FormatFloat(change, 'g', -1, 64),
					"samples": strings.Join(points, ", "),
				},
			})
		}
	}
	if len(evidence) == 0 {
		gaps = append(gaps, "No configured observability-agent metrics were returned; application request rate and latency metrics are not implemented.")
	}
	if hadQueryFailure {
		return evidence, gaps, errors.New("one or more Prometheus metric queries failed")
	}
	return evidence, gaps, nil
}

func (s *sources) get(ctx context.Context, target string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errors.New("invalid observability source URL")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, errors.New("observability source is unreachable")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceResponse+1))
	if err != nil {
		return nil, errors.New("failed to read observability response")
	}
	if len(body) > maxSourceResponse {
		return nil, errors.New("observability response exceeded 2 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("observability source returned HTTP %d", resp.StatusCode)
	}
	return body, nil
}

func clone(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
