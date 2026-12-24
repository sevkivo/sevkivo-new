// Package model defines the data types that flow through the agent pipeline.
package model

import (
	"strings"
	"time"
)

// Raw is what a source adapter hands to the pipeline: one unparsed line plus
// metadata that only the source knows (container name, compose service, ...).
type Raw struct {
	Source      string // adapter name, e.g. "docker-files"
	ContainerID string
	Line        []byte
	ObservedAt  time.Time
	Meta        map[string]string // read-only after creation; copied by the parser
}

// Severity uses the OpenTelemetry severity numbers.
type Severity int

const (
	SeverityUnspecified Severity = 0
	SeverityTrace       Severity = 1
	SeverityDebug       Severity = 5
	SeverityInfo        Severity = 9
	SeverityWarn        Severity = 13
	SeverityError       Severity = 17
	SeverityFatal       Severity = 21
)

// Text returns the canonical severity text, or "" when unspecified.
func (s Severity) Text() string {
	switch {
	case s >= SeverityFatal:
		return "FATAL"
	case s >= SeverityError:
		return "ERROR"
	case s >= SeverityWarn:
		return "WARN"
	case s >= SeverityInfo:
		return "INFO"
	case s >= SeverityDebug:
		return "DEBUG"
	case s >= SeverityTrace:
		return "TRACE"
	default:
		return ""
	}
}

// ParseSeverity maps common level spellings to a Severity.
// Unknown input yields SeverityUnspecified rather than a guess.
func ParseSeverity(s string) Severity {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "trace", "finest", "finer":
		return SeverityTrace
	case "debug", "dbg", "fine":
		return SeverityDebug
	case "info", "information", "informational", "notice":
		return SeverityInfo
	case "warn", "warning":
		return SeverityWarn
	case "error", "err", "severe":
		return SeverityError
	case "fatal", "critical", "crit", "panic", "emerg", "emergency", "alert":
		return SeverityFatal
	}
	return SeverityUnspecified
}

// Record is a normalized log record, ready to be exported.
type Record struct {
	Timestamp  time.Time
	ObservedAt time.Time
	Severity   Severity
	Body       string
	TraceID    string // 32 lowercase hex chars, or ""
	SpanID     string // 16 lowercase hex chars, or ""
	Attributes map[string]string
	Resource   map[string]string
}
