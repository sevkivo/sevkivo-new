package config

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "https://collector:4318", "OBS_HOST_NAME": "h"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.StartAt != "end" || c.Delivery.QueuePolicy != "block" || c.Delivery.BatchSize != 512 {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if c.Delivery.RetryMax != 0 {
		t.Errorf("retry max default should be 0 (unbounded), got %d", c.Delivery.RetryMax)
	}
	if len(c.ExcludeServices) != 1 || c.ExcludeServices[0] != "obs-agent" {
		t.Errorf("the agent must exclude itself by default: %v", c.ExcludeServices)
	}
	if !c.OTLP.Gzip || !c.RedactEmails {
		t.Errorf("gzip and email redaction should default to on")
	}
	if c.HTTPAddr != "127.0.0.1:9464" {
		t.Errorf("health listener should bind to loopback by default, got %s", c.HTTPAddr)
	}
}

func TestEndpointRequired(t *testing.T) {
	_, err := Load(env(nil))
	if err == nil || !strings.Contains(err.Error(), "OBS_OTLP_ENDPOINT is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlainHTTPRequiresInsecureFlag(t *testing.T) {
	_, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "http://collector:4318"}))
	if err == nil || !strings.Contains(err.Error(), "OBS_OTLP_INSECURE") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "http://collector:4318", "OBS_OTLP_INSECURE": "true"})); err != nil {
		t.Fatalf("insecure http should be accepted when explicitly enabled: %v", err)
	}
}

func TestClientCertAndKeyTogether(t *testing.T) {
	_, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "https://c:4318", "OBS_OTLP_CLIENT_CERT_FILE": "/x"}))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestInvalidValuesAreAllReported(t *testing.T) {
	_, err := Load(env(map[string]string{
		"OBS_OTLP_ENDPOINT": "https://c:4318",
		"OBS_BATCH_SIZE":    "abc",
		"OBS_BATCH_TIMEOUT": "soon",
		"OBS_QUEUE_POLICY":  "yolo",
		"OBS_START_AT":      "middle",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"OBS_BATCH_SIZE", "OBS_BATCH_TIMEOUT", "OBS_QUEUE_POLICY", "OBS_START_AT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestOverridesAndLists(t *testing.T) {
	c, err := Load(env(map[string]string{
		"OBS_OTLP_ENDPOINT":    "https://c:4318",
		"OBS_INCLUDE_SERVICES": "orders, payment ,notif*",
		"OBS_EXPORT_TIMEOUT":   "3s",
		"OBS_RETRY_MAX":        "7",
		"OBS_OTLP_GZIP":        "false",
		"OBS_POLL_INTERVAL":    "50ms",
		"OBS_REDACT_EMAILS":    "false",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.IncludeServices, "|"); got != "orders|payment|notif*" {
		t.Errorf("include = %s", got)
	}
	if c.OTLP.Timeout != 3*time.Second || c.Delivery.RetryMax != 7 || c.OTLP.Gzip || c.PollInterval != 50*time.Millisecond || c.RedactEmails {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestSummaryMasksSecrets(t *testing.T) {
	c, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "https://c:4318", "OBS_OTLP_TOKEN": "super-secret"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.Summary(), "super-secret") {
		t.Error("summary leaks the token")
	}
}
