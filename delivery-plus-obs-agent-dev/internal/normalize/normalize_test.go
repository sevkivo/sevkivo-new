package normalize

import (
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func newRec(body string) *model.Record {
	return &model.Record{Body: body, Attributes: map[string]string{}, Resource: map[string]string{}}
}

func TestJSONLog(t *testing.T) {
	rec := newRec(`{"level":"error","msg":"payment failed","order_id":42,"trace_id":"4BF92F3577B34DA6A3CE929D0E0E4736","span_id":"00f067aa0ba902b7","time":"2024-05-01T10:00:00Z","nested":{"a":1}}`)
	New().Apply(rec)

	if rec.Body != "payment failed" {
		t.Errorf("body = %q", rec.Body)
	}
	if rec.Severity != model.SeverityError {
		t.Errorf("severity = %v", rec.Severity)
	}
	if rec.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace id = %q", rec.TraceID)
	}
	if rec.SpanID != "00f067aa0ba902b7" {
		t.Errorf("span id = %q", rec.SpanID)
	}
	if !rec.Timestamp.Equal(time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("timestamp = %v", rec.Timestamp)
	}
	if rec.Attributes["order_id"] != "42" {
		t.Errorf("order_id attr = %q", rec.Attributes["order_id"])
	}
	if rec.Attributes["nested"] != `{"a":1}` {
		t.Errorf("nested attr = %q", rec.Attributes["nested"])
	}
	for _, consumed := range []string{"level", "msg", "trace_id", "span_id", "time"} {
		if _, ok := rec.Attributes[consumed]; ok {
			t.Errorf("%s should not remain as attribute", consumed)
		}
	}
}

func TestJSONWithoutMessageKeepsOriginalBody(t *testing.T) {
	orig := `{"level":"warn","user":"x"}`
	rec := newRec(orig)
	New().Apply(rec)
	if rec.Body != orig {
		t.Errorf("body changed: %q", rec.Body)
	}
	if rec.Severity != model.SeverityWarn {
		t.Errorf("severity = %v", rec.Severity)
	}
	if len(rec.Attributes) != 0 {
		t.Errorf("unexpected attributes: %v", rec.Attributes)
	}
}

func TestInvalidTraceIDIgnored(t *testing.T) {
	rec := newRec(`{"msg":"x","trace_id":"zzz"}`)
	New().Apply(rec)
	if rec.TraceID != "" {
		t.Errorf("trace id = %q", rec.TraceID)
	}
	if rec.Attributes["trace_id"] != "zzz" {
		t.Errorf("invalid trace id should stay an attribute: %v", rec.Attributes)
	}
}

func TestZeroTraceIDIgnored(t *testing.T) {
	rec := newRec(`{"msg":"x","trace_id":"00000000000000000000000000000000"}`)
	New().Apply(rec)
	if rec.TraceID != "" {
		t.Errorf("all-zero trace id must be ignored, got %q", rec.TraceID)
	}
}

func TestPlainTextSeverity(t *testing.T) {
	cases := map[string]model.Severity{
		"2024/05/01 ERROR connection refused":      model.SeverityError,
		"[WARNING] disk almost full":               model.SeverityWarn,
		"level=info msg=started":                   model.SeverityInfo,
		"just some text without any level":         model.SeverityUnspecified,
		"the information was lost":                 model.SeverityUnspecified,
		"DEBUG cache miss key=abc":                 model.SeverityDebug,
		"panic: runtime error: index out of range": model.SeverityFatal,
	}
	for body, want := range cases {
		rec := newRec(body)
		New().Apply(rec)
		if rec.Severity != want {
			t.Errorf("%q: severity = %v, want %v", body, rec.Severity, want)
		}
	}
}

func TestPlainTextTraceID(t *testing.T) {
	rec := newRec("handled request trace_id=4bf92f3577b34da6a3ce929d0e0e4736 status=200")
	New().Apply(rec)
	if rec.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace id = %q", rec.TraceID)
	}
}

func TestAttributeCountIsBounded(t *testing.T) {
	body := `{"msg":"x"`
	for i := 0; i < 200; i++ {
		body += `,"k` + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + `":1`
	}
	body += `}`
	rec := newRec(body)
	New().Apply(rec)
	if len(rec.Attributes) > maxAttrs {
		t.Errorf("attributes = %d, want <= %d", len(rec.Attributes), maxAttrs)
	}
}
