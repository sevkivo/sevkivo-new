package investigator

import (
	"context"
	"time"
)

type Incident struct {
	ID          string            `json:"incident_id,omitempty"`
	AlertName   string            `json:"alert_name"`
	Severity    string            `json:"severity"`
	ServiceName string            `json:"service_name"`
	HostName    string            `json:"host_name,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Summary     string            `json:"summary"`
	Description string            `json:"description,omitempty"`
	StartTime   time.Time         `json:"start_time"`
	EndTime     time.Time         `json:"end_time"`
	TraceID     string            `json:"trace_id,omitempty"`
	RequestID   string            `json:"request_id,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
}

type Evidence struct {
	ID        string            `json:"evidence_id"`
	Source    string            `json:"source"`
	Timestamp time.Time         `json:"timestamp"`
	Statement string            `json:"statement"`
	Fields    map[string]string `json:"fields,omitempty"`
}

type Fact struct {
	Statement  string    `json:"statement"`
	Source     string    `json:"source"`
	Timestamp  time.Time `json:"timestamp,omitempty"`
	EvidenceID string    `json:"evidence_id"`
}

type Hypothesis struct {
	Description           string   `json:"description"`
	Confidence            string   `json:"confidence"`
	SupportingEvidence    []string `json:"supporting_evidence"`
	ContradictingEvidence []string `json:"contradicting_evidence"`
	MissingEvidence       []string `json:"missing_evidence"`
}

type TimelineEvent struct {
	Timestamp  time.Time `json:"timestamp"`
	Event      string    `json:"event"`
	Source     string    `json:"source"`
	EvidenceID string    `json:"evidence_id"`
}

type Diagnostic struct {
	Action                    string `json:"action"`
	Risk                      string `json:"risk"`
	RequiresApproval          bool   `json:"requires_approval"`
	AutomaticExecutionAllowed bool   `json:"automatic_execution_allowed"`
}

type Report struct {
	IncidentID                 string          `json:"incident_id"`
	Incident                   Incident        `json:"incident"`
	Status                     string          `json:"status"`
	Phase                      string          `json:"phase"`
	AnalysisMode               string          `json:"analysis_mode"`
	Summary                    string          `json:"summary"`
	ObservedFacts              []Fact          `json:"observed_facts"`
	Hypotheses                 []Hypothesis    `json:"hypotheses"`
	Timeline                   []TimelineEvent `json:"timeline"`
	RecommendedDiagnostics     []Diagnostic    `json:"recommended_diagnostics"`
	RemediationRecommendations []string        `json:"remediation_recommendations"`
	EvidenceGaps               []string        `json:"evidence_gaps"`
	Evidence                   []Evidence      `json:"evidence"`
	Errors                     []string        `json:"errors,omitempty"`
	StartedAt                  time.Time       `json:"started_at"`
	UpdatedAt                  time.Time       `json:"updated_at"`
}

type LogSource interface {
	Query(ctx context.Context, incident Incident) ([]Evidence, []string, error)
}

type MetricsSource interface {
	Query(ctx context.Context, incident Incident) ([]Evidence, []string, error)
}

type LLMProvider interface {
	Analyze(context.Context, Incident, []Evidence) (Analysis, error)
}
