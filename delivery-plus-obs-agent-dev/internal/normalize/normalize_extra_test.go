package normalize

// Added during verification; not compiled or run yet.

import (
	"strings"
	"testing"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestPlainTextTraceIDForms(t *testing.T) {
	const id = "4bf92f3577b34da6a3ce929d0e0e4736"
	cases := []struct {
		name, body, want string
	}{
		{"snake", "x trace_id=" + id + " y", id},
		{"camel", "x traceId=" + id, id},
		{"dotted colon quoted", `x trace.id: "` + id + `"`, id},
		{"uppercase is lowered", "trace_id=" + strings.ToUpper(id), id},
		{"31 hex chars", "trace_id=" + id[:31], ""},
		{"33 hex chars", "trace_id=" + id + "0", ""},
		{"all zero", "trace_id=00000000000000000000000000000000", ""},
		{"no key", "value " + id, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := newRec(c.body)
			New().Apply(rec)
			if rec.TraceID != c.want {
				t.Errorf("trace id = %q, want %q", rec.TraceID, c.want)
			}
		})
	}
}

func TestJSONKeyPrecedenceAndVariants(t *testing.T) {
	rec := newRec(`{"message":"second","msg":"first","severity":"WARNING","traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)
	New().Apply(rec)
	if rec.Body != "first" { // msg is listed before message
		t.Errorf("body = %q", rec.Body)
	}
	if rec.Severity != model.SeverityWarn {
		t.Errorf("severity = %v", rec.Severity)
	}
	if rec.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace id = %q", rec.TraceID)
	}
	if rec.Attributes["message"] != "second" {
		t.Errorf("unused message key should stay an attribute: %v", rec.Attributes)
	}
}

func TestLongAttributeValuesAreTruncated(t *testing.T) {
	rec := newRec(`{"msg":"x","big":"` + strings.Repeat("é", maxAttrLen) + `"}`)
	New().Apply(rec)
	if v := rec.Attributes["big"]; len(v) > maxAttrLen || len(v) == 0 {
		t.Errorf("len = %d, want 1..%d", len(v), maxAttrLen)
	}
}

func FuzzNormalizeApply(f *testing.F) {
	for _, s := range []string{
		"", "{}", `{"msg":"x"}`, `{"msg":"x","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"}`,
		"ERROR boom", "trace_id=4bf92f3577b34da6a3ce929d0e0e4736", `{"a":`, "\xff{\"msg\":\"\xff\"}",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body string) {
		rec := newRec(body)
		New().Apply(rec) // must not panic
		if rec.TraceID != "" && !hex32.MatchString(rec.TraceID) {
			t.Fatalf("bad trace id %q", rec.TraceID)
		}
		if rec.TraceID != strings.ToLower(rec.TraceID) {
			t.Fatalf("trace id not lowercase: %q", rec.TraceID)
		}
		if rec.SpanID != "" && !hex16.MatchString(rec.SpanID) {
			t.Fatalf("bad span id %q", rec.SpanID)
		}
		if len(rec.Attributes) > maxAttrs {
			t.Fatalf("%d attributes", len(rec.Attributes))
		}
		for k, v := range rec.Attributes {
			if len(v) > maxAttrLen {
				t.Fatalf("attribute %q has %d bytes", k, len(v))
			}
		}
	})
}
