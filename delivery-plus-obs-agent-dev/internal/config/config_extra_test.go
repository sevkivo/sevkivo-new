package config

// Added during verification; not compiled or run yet. Uses env() from config_test.go.

import (
	"strings"
	"testing"
)

func TestNegativeRetryMaxIsRejectedButZeroIsFine(t *testing.T) {
	_, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "https://c:4318", "OBS_RETRY_MAX": "-1"}))
	if err == nil || !strings.Contains(err.Error(), "OBS_RETRY_MAX") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Load(env(map[string]string{"OBS_OTLP_ENDPOINT": "https://c:4318", "OBS_RETRY_MAX": "0"})); err != nil {
		t.Fatalf("0 means retry until shutdown and must be accepted: %v", err)
	}
}

func TestValidationErrorsAreInStableOrder(t *testing.T) {
	m := map[string]string{"OBS_OTLP_ENDPOINT": "https://c:4318", "OBS_BATCH_SIZE": "0", "OBS_QUEUE_SIZE": "0", "OBS_MAX_LINE_BYTES": "0"}
	var first string
	for i := 0; i < 20; i++ {
		_, err := Load(env(m))
		if err == nil {
			t.Fatal("expected an error")
		}
		if i == 0 {
			first = err.Error()
			a, b, c := strings.Index(first, "OBS_BATCH_SIZE"), strings.Index(first, "OBS_QUEUE_SIZE"), strings.Index(first, "OBS_MAX_LINE_BYTES")
			if a < 0 || a > b || b > c {
				t.Fatalf("unexpected order: %q", first)
			}
		} else if err.Error() != first {
			t.Fatalf("error text changed between runs:\n%q\n%q", first, err.Error())
		}
	}
}
