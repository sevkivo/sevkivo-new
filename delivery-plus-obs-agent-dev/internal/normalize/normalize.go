// Package normalize maps application-level log content (structured JSON or
// plain text) onto the common Record schema: message, severity, trace context
// and attributes.
package normalize

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

const (
	maxAttrs   = 64
	maxAttrLen = 4096
)

var (
	msgKeys   = []string{"msg", "message", "log", "event"}
	levelKeys = []string{"level", "severity", "lvl", "levelname", "log.level"}
	traceKeys = []string{"trace_id", "traceId", "traceid", "trace.id"}
	spanKeys  = []string{"span_id", "spanId", "spanid", "span.id"}
	timeKeys  = []string{"time", "timestamp", "ts", "@timestamp"}

	plainLevel = regexp.MustCompile(`(?i)\b(trace|debug|info|warn(?:ing)?|error|err|fatal|critical|panic)\b`)
	plainTrace = regexp.MustCompile(`(?i)\btrace[_.-]?id["']?\s*[:=]\s*["']?([0-9a-f]{32})\b`)
	hex32      = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
	hex16      = regexp.MustCompile(`^[0-9a-fA-F]{16}$`)
)

// Normalizer is stateless and safe for concurrent use.
type Normalizer struct{}

func New() *Normalizer { return &Normalizer{} }

// Apply fills severity, trace context, timestamp and attributes on rec.
// It never invents values: unknown severity stays unspecified.
func (n *Normalizer) Apply(rec *model.Record) {
	body := strings.TrimSpace(rec.Body)
	if len(body) > 1 && body[0] == '{' && body[len(body)-1] == '}' {
		if applyJSON(rec, body) {
			return
		}
	}
	applyPlain(rec, body)
}

func applyJSON(rec *model.Record, body string) bool {
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return false
	}
	consumed := map[string]bool{}

	msgFound := false
	for _, k := range msgKeys {
		if s, ok := m[k].(string); ok && s != "" {
			rec.Body = s
			consumed[k] = true
			msgFound = true
			break
		}
	}
	for _, k := range levelKeys {
		if s, ok := m[k].(string); ok {
			if sev := model.ParseSeverity(s); sev != model.SeverityUnspecified {
				rec.Severity = sev
				consumed[k] = true
				break
			}
		}
	}
	for _, k := range traceKeys {
		if s, ok := m[k].(string); ok && hex32.MatchString(s) && !allZero(s) {
			rec.TraceID = strings.ToLower(s)
			consumed[k] = true
			break
		}
	}
	for _, k := range spanKeys {
		if s, ok := m[k].(string); ok && hex16.MatchString(s) && !allZero(s) {
			rec.SpanID = strings.ToLower(s)
			consumed[k] = true
			break
		}
	}
	for _, k := range timeKeys {
		if s, ok := m[k].(string); ok {
			if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
				rec.Timestamp = ts
				consumed[k] = true
				break
			}
		}
	}

	// Without a recognizable message field the original JSON stays as the
	// body, so adding attributes would only duplicate it.
	if !msgFound {
		return true
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if !consumed[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(rec.Attributes) >= maxAttrs {
			break
		}
		rec.Attributes[k] = stringify(m[k])
	}
	return true
}

func applyPlain(rec *model.Record, body string) {
	head := body
	if len(head) > 96 {
		head = head[:96]
	}
	if loc := plainLevel.FindString(head); loc != "" {
		rec.Severity = model.ParseSeverity(loc)
	}
	probe := body
	if len(probe) > maxAttrLen {
		probe = probe[:maxAttrLen]
	}
	if m := plainTrace.FindStringSubmatch(probe); m != nil && !allZero(m[1]) {
		rec.TraceID = strings.ToLower(m[1])
	}
}

func stringify(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		s = ""
	case string:
		s = x
	case json.Number:
		s = x.String()
	case bool:
		s = strconv.FormatBool(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		s = string(b)
	}
	if len(s) > maxAttrLen {
		s = strings.ToValidUTF8(s[:maxAttrLen], "")
	}
	return s
}

func allZero(s string) bool {
	return strings.Trim(s, "0") == ""
}
