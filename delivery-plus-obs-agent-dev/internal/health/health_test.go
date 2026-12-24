package health

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/delivery-plus/obs-agent/internal/metrics"
)

func get(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
	return rr
}

func TestEndpoints(t *testing.T) {
	reg := metrics.New()
	reg.Counter("x_total", "x").Add(3)
	s := New(reg)

	if rr := get(t, s, "/healthz"); rr.Code != 200 {
		t.Errorf("healthz = %d", rr.Code)
	}
	if rr := get(t, s, "/readyz"); rr.Code != 503 {
		t.Errorf("readyz before ready = %d", rr.Code)
	}
	s.SetReady(true)
	if rr := get(t, s, "/readyz"); rr.Code != 200 {
		t.Errorf("readyz after ready = %d", rr.Code)
	}
	rr := get(t, s, "/metrics")
	if !strings.Contains(rr.Body.String(), "x_total 3") {
		t.Errorf("metrics body = %q", rr.Body.String())
	}
}
