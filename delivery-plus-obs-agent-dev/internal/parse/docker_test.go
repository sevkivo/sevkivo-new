package parse

import (
	"testing"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestDockerParsesEnvelope(t *testing.T) {
	raw := model.Raw{
		Line:       []byte(`{"log":"hello world\n","stream":"stderr","time":"2024-05-01T10:00:00.123456789Z"}`),
		ObservedAt: time.Unix(100, 0),
		Meta:       map[string]string{"service.name": "orders"},
	}
	rec, err := Docker(raw)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Body != "hello world" {
		t.Errorf("body = %q", rec.Body)
	}
	if rec.Attributes["log.iostream"] != "stderr" {
		t.Errorf("stream attr missing: %v", rec.Attributes)
	}
	if rec.Resource["service.name"] != "orders" {
		t.Errorf("resource not copied: %v", rec.Resource)
	}
	if rec.Timestamp.UnixNano() != time.Date(2024, 5, 1, 10, 0, 0, 123456789, time.UTC).UnixNano() {
		t.Errorf("timestamp = %v", rec.Timestamp)
	}
}

func TestDockerMetaIsCopied(t *testing.T) {
	meta := map[string]string{"a": "1"}
	rec, err := Docker(model.Raw{Line: []byte(`{"log":"x\n","stream":"stdout","time":"2024-05-01T10:00:00Z"}`), Meta: meta})
	if err != nil {
		t.Fatal(err)
	}
	rec.Resource["a"] = "changed"
	if meta["a"] != "1" {
		t.Error("parser must not share the source's metadata map")
	}
}

func TestDockerMissingTimeFallsBackToObserved(t *testing.T) {
	obs := time.Unix(500, 0)
	rec, err := Docker(model.Raw{Line: []byte(`{"log":"x\n","stream":"stdout"}`), ObservedAt: obs})
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Timestamp.Equal(obs) {
		t.Errorf("timestamp = %v, want %v", rec.Timestamp, obs)
	}
}

func TestDockerInvalid(t *testing.T) {
	if _, err := Docker(model.Raw{Line: []byte(`not json`)}); err == nil {
		t.Fatal("expected error")
	}
}
