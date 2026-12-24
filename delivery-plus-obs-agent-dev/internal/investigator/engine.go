package investigator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
	"github.com/delivery-plus/obs-agent/internal/redact"
)

type Engine struct {
	cfg      Config
	store    Store
	logs     LogSource
	metrics  MetricsSource
	llm      LLMProvider
	scrub    *redact.Redactor
	log      *slog.Logger
	registry *metrics.Registry
	mu       sync.Mutex
	inflight map[string]chan struct{}
}

func NewEngine(cfg Config, store Store, log *slog.Logger, registry *metrics.Registry) *Engine {
	if registry == nil {
		registry = metrics.New()
	}
	if log == nil {
		log = slog.Default()
	}
	if cfg.MaxInputRecords <= 0 {
		cfg.MaxInputRecords = 200
	}
	src := newSources(cfg)
	return &Engine{
		cfg:      cfg,
		store:    store,
		logs:     logAdapter{src},
		metrics:  metricAdapter{src},
		llm:      newLLM(cfg),
		scrub:    redact.New(redact.Options{Emails: true}),
		log:      log,
		registry: registry,
		inflight: make(map[string]chan struct{}),
	}
}

type logAdapter struct{ s *sources }

func (a logAdapter) Query(ctx context.Context, i Incident) ([]Evidence, []string, error) {
	return a.s.QueryLogs(ctx, i)
}

func (a logAdapter) CloseIdleConnections() { a.s.CloseIdleConnections() }

type metricAdapter struct{ s *sources }

func (a metricAdapter) Query(ctx context.Context, i Incident) ([]Evidence, []string, error) {
	return a.s.QueryMetrics(ctx, i)
}

func (a metricAdapter) CloseIdleConnections() { a.s.CloseIdleConnections() }

func (e *Engine) Investigate(ctx context.Context, incident Incident) (Report, error) {
	started := time.Now().UTC()
	incident, err := ValidateIncident(incident, started)
	if err != nil {
		return Report{}, err
	}
	incident = e.sanitizeIncident(incident)
	if incident.ID == "" {
		incident.ID, err = GenerateID()
		if err != nil {
			return Report{}, err
		}
	}
	e.mu.Lock()
	if done, exists := e.inflight[incident.ID]; exists {
		e.mu.Unlock()
		select {
		case <-done:
			return e.store.Get(incident.ID)
		case <-ctx.Done():
			return Report{}, ctx.Err()
		}
	}
	done := make(chan struct{})
	e.inflight[incident.ID] = done
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.inflight, incident.ID)
		close(done)
		e.mu.Unlock()
	}()

	if previous, getErr := e.store.Get(incident.ID); getErr == nil {
		return previous, nil
	} else if !os.IsNotExist(getErr) {
		return Report{}, fmt.Errorf("read existing investigation: %w", getErr)
	}
	report := Report{
		IncidentID: incident.ID,
		Incident:   incident,
		Status:     "accepted",
		Phase:      "accepted",
		Summary:    incident.Summary,
		StartedAt:  started,
		UpdatedAt:  started,
	}
	if err := e.save(&report); err != nil {
		return Report{}, err
	}
	e.registry.Counter("ai_investigator_investigations_started_total", "Investigations accepted.").Inc()
	e.log.Info("investigation accepted", "incident_id", report.IncidentID, "service", incident.ServiceName)

	report.Status, report.Phase = "collecting_evidence", "collecting_evidence"
	if err := e.save(&report); err != nil {
		return report, err
	}
	sourceCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	type collected struct {
		evidence []Evidence
		gaps     []string
		err      error
		source   string
	}
	ch := make(chan collected, 2)
	go func() {
		ev, gaps, err := e.logs.Query(sourceCtx, incident)
		ch <- collected{ev, gaps, err, "loki"}
	}()
	go func() {
		ev, gaps, err := e.metrics.Query(sourceCtx, incident)
		ch <- collected{ev, gaps, err, "prometheus"}
	}()
	var all []Evidence
	sourceFailed := false
	for range 2 {
		result := <-ch
		all = append(all, result.evidence...)
		report.EvidenceGaps = append(report.EvidenceGaps, result.gaps...)
		if result.err != nil {
			sourceFailed = true
			report.Errors = append(report.Errors, result.source+" evidence collection failed.")
			e.registry.Counter("ai_investigator_source_failures_total", "Evidence source failures.", "source", result.source).Inc()
		}
	}
	report.Evidence = normalizeEvidence(all, e.scrub, e.cfg.MaxInputRecords)
	report.EvidenceGaps = append(report.EvidenceGaps,
		"Deployment history source is not configured; no deployment event is available for correlation.",
		"Current Prometheus configuration includes agent self-metrics only; application request/error/latency metrics are unavailable.")
	report.Status, report.Phase = "analyzing", "analyzing"
	if err := e.save(&report); err != nil {
		return report, err
	}

	var output Analysis
	if e.llm == nil {
		output = baselineAnalysis(report.Evidence)
		report.AnalysisMode = "deterministic"
	} else {
		llmCtx, llmCancel := context.WithTimeout(ctx, e.cfg.AIRequestTimeout)
		output, err = e.llm.Analyze(llmCtx, incident, report.Evidence)
		llmCancel()
		if err != nil {
			e.registry.Counter("ai_investigator_llm_failures_total", "LLM provider failures.").Inc()
			report.Errors = append(report.Errors, "AI analysis failed; deterministic evidence summary is returned.")
			report.EvidenceGaps = append(report.EvidenceGaps, "LLM analysis is unavailable or returned an invalid report.")
			output = baselineAnalysis(report.Evidence)
			report.AnalysisMode = "deterministic_fallback"
		} else {
			if err = validateAnalysis(output, report.Evidence); err != nil {
				e.registry.Counter("ai_investigator_llm_failures_total", "LLM provider failures.").Inc()
				report.Errors = append(report.Errors, "AI analysis returned an invalid report; deterministic evidence summary is returned.")
				report.EvidenceGaps = append(report.EvidenceGaps, "LLM report failed schema and evidence-reference validation.")
				output = baselineAnalysis(report.Evidence)
				report.AnalysisMode = "deterministic_fallback"
			} else {
				report.AnalysisMode = "llm"
			}
		}
	}
	applyAnalysis(&report, output, e.scrub)
	if len(report.Errors) > 0 || len(report.Evidence) == 0 || sourceFailed || report.AnalysisMode == "deterministic_fallback" {
		report.Status = "partial"
	} else {
		report.Status = "completed"
	}
	report.Phase = "completed"
	report.UpdatedAt = time.Now().UTC()
	if err := e.store.Save(report); err != nil {
		return report, fmt.Errorf("persist investigation report: %w", err)
	}
	e.registry.Counter("ai_investigator_investigations_total", "Finished investigations, by status.", "status", report.Status).Inc()
	e.registry.Counter("ai_investigator_duration_seconds_total", "Total investigation duration in whole seconds.").Add(int64(time.Since(started).Seconds()))
	e.log.Info("investigation finished", "incident_id", report.IncidentID, "status", report.Status, "evidence_count", len(report.Evidence))
	return report, nil
}

func (e *Engine) Get(id string) (Report, error) { return e.store.Get(id) }

func (e *Engine) Close() {
	if p, ok := e.logs.(interface{ CloseIdleConnections() }); ok {
		p.CloseIdleConnections()
	}
	if p, ok := e.metrics.(interface{ CloseIdleConnections() }); ok {
		p.CloseIdleConnections()
	}
	if p, ok := e.llm.(interface{ CloseIdleConnections() }); ok {
		p.CloseIdleConnections()
	}
}

func (e *Engine) save(r *Report) error {
	r.UpdatedAt = time.Now().UTC()
	if err := e.store.Save(*r); err != nil {
		return fmt.Errorf("persist investigation state: %w", err)
	}
	return nil
}

func (e *Engine) sanitizeIncident(i Incident) Incident {
	i.AlertName = e.scrub.String(i.AlertName)
	i.Summary = e.scrub.String(i.Summary)
	i.Description = e.scrub.String(i.Description)
	for key, value := range i.Labels {
		i.Labels[key] = e.scrub.String(value)
	}
	return i
}

func normalizeEvidence(all []Evidence, scrub *redact.Redactor, maxRecords int) []Evidence {
	seen := make(map[string]struct{}, len(all))
	out := make([]Evidence, 0, min(len(all), maxRecords))
	for _, ev := range all {
		ev.Statement = truncate(scrub.String(strings.TrimSpace(ev.Statement)), 2048)
		if ev.Statement == "" {
			continue
		}
		key := ev.Source + "\x00" + strings.ToLower(ev.Statement)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if len(out) >= maxRecords {
			break
		}
		ev.ID = fmt.Sprintf("evidence-%03d", len(out)+1)
		ev.Timestamp = ev.Timestamp.UTC()
		record := model.Record{Attributes: ev.Fields, Resource: map[string]string{}}
		scrub.Apply(&record)
		ev.Fields = record.Attributes
		for k, v := range ev.Fields {
			ev.Fields[k] = truncate(v, 512)
		}
		out = append(out, ev)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Timestamp.Before(out[j].Timestamp) })
	return out
}

func baselineAnalysis(evidence []Evidence) Analysis {
	out := Analysis{
		Summary:                    "Evidence collection completed, but the available data is not sufficient to establish a verified root cause.",
		ObservedFacts:              []Fact{},
		Hypotheses:                 []Hypothesis{},
		Timeline:                   []TimelineEvent{},
		RecommendedDiagnostics:     []Diagnostic{},
		RemediationRecommendations: []string{},
		EvidenceGaps:               []string{},
	}
	for _, ev := range evidence {
		out.ObservedFacts = append(out.ObservedFacts, Fact{
			Statement:  ev.Statement,
			Source:     ev.Source,
			Timestamp:  ev.Timestamp,
			EvidenceID: ev.ID,
		})
		out.Timeline = append(out.Timeline, TimelineEvent{
			Timestamp:  ev.Timestamp,
			Event:      truncate(ev.Statement, 300),
			Source:     ev.Source,
			EvidenceID: ev.ID,
		})
	}
	if len(evidence) == 0 {
		out.EvidenceGaps = append(out.EvidenceGaps, "No usable log or metric evidence was found; no root cause can be determined.")
	}
	out.RecommendedDiagnostics = append(out.RecommendedDiagnostics, Diagnostic{
		Action:                    "Compare the incident window with recent service changes and inspect the affected service's dependency health.",
		Risk:                      "low",
		RequiresApproval:          false,
		AutomaticExecutionAllowed: false,
	})
	return out
}

func validateAnalysis(out Analysis, evidence []Evidence) error {
	if strings.TrimSpace(out.Summary) == "" || len(out.Summary) > 1024 ||
		len(out.ObservedFacts) > 50 || len(out.Hypotheses) > 20 ||
		len(out.Timeline) > 100 || len(out.RecommendedDiagnostics) > 20 ||
		len(out.RemediationRecommendations) > 20 || len(out.EvidenceGaps) > 50 {
		return errors.New("analysis fields exceed allowed limits")
	}
	byID := make(map[string]Evidence, len(evidence))
	for _, ev := range evidence {
		byID[ev.ID] = ev
	}
	for _, fact := range out.ObservedFacts {
		ev, ok := byID[fact.EvidenceID]
		if !ok || fact.Source != ev.Source || fact.Timestamp.IsZero() || !fact.Timestamp.Equal(ev.Timestamp) || fact.Statement == "" || len(fact.Statement) > 1024 {
			return errors.New("observed fact is not linked to valid evidence")
		}
	}
	for _, h := range out.Hypotheses {
		if h.Description == "" || len(h.Description) > 1024 || (h.Confidence != "low" && h.Confidence != "medium" && h.Confidence != "high") {
			return errors.New("invalid hypothesis")
		}
		for _, ids := range [][]string{h.SupportingEvidence, h.ContradictingEvidence} {
			for _, id := range ids {
				if _, ok := byID[id]; !ok {
					return errors.New("hypothesis references unknown evidence")
				}
			}
		}
	}
	for _, event := range out.Timeline {
		ev, ok := byID[event.EvidenceID]
		if !ok || event.Event == "" || len(event.Event) > 512 || event.Source != ev.Source || !event.Timestamp.Equal(ev.Timestamp) {
			return errors.New("timeline event is not linked to valid evidence")
		}
	}
	for _, d := range out.RecommendedDiagnostics {
		if d.Action == "" || len(d.Action) > 512 || (d.Risk != "low" && d.Risk != "medium" && d.Risk != "high") || !safeDiagnostic(d.Action) {
			return errors.New("invalid diagnostic recommendation")
		}
	}
	for _, s := range out.RemediationRecommendations {
		if len(s) > 1024 || !safeDiagnostic(s) {
			return errors.New("unsafe remediation recommendation")
		}
	}
	for _, s := range out.EvidenceGaps {
		if len(s) > 1024 {
			return errors.New("analysis text exceeds allowed length")
		}
	}
	return nil
}

func safeDiagnostic(s string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "inspect", "check", "compare", "review", "verify", "query", "measure",
		"confirm", "examine", "validate", "correlate", "collect", "capture",
		"test", "monitor", "look":
	default:
		return false
	}
	lower := strings.ToLower(s)
	for _, blocked := range []string{
		"shell", "command", "script", "execute", "delete", "drop ", "restart",
		"deploy ", "rollback", "roll back", "modify", "change configuration",
		"kill ", "terminate", "reboot", "scale ", "edit ", "patch ",
	} {
		if strings.Contains(lower, blocked) {
			return false
		}
	}
	return true
}

func applyAnalysis(report *Report, out Analysis, scrub *redact.Redactor) {
	report.Summary = truncate(scrub.String(out.Summary), 1024)
	report.ObservedFacts = out.ObservedFacts
	for i := range report.ObservedFacts {
		report.ObservedFacts[i].Statement = truncate(scrub.String(report.ObservedFacts[i].Statement), 1024)
	}
	report.Hypotheses = out.Hypotheses
	for i := range report.Hypotheses {
		report.Hypotheses[i].Description = truncate(scrub.String(report.Hypotheses[i].Description), 1024)
	}
	report.Timeline = out.Timeline
	for i := range report.Timeline {
		report.Timeline[i].Event = truncate(scrub.String(report.Timeline[i].Event), 512)
	}
	report.RecommendedDiagnostics = out.RecommendedDiagnostics
	for i := range report.RecommendedDiagnostics {
		report.RecommendedDiagnostics[i].Action = truncate(scrub.String(report.RecommendedDiagnostics[i].Action), 512)
		report.RecommendedDiagnostics[i].AutomaticExecutionAllowed = false
	}
	report.RemediationRecommendations = out.RemediationRecommendations
	for i := range report.RemediationRecommendations {
		report.RemediationRecommendations[i] = truncate(scrub.String(report.RemediationRecommendations[i]), 1024)
	}
	for _, gap := range out.EvidenceGaps {
		report.EvidenceGaps = append(report.EvidenceGaps, truncate(scrub.String(gap), 1024))
	}
}
