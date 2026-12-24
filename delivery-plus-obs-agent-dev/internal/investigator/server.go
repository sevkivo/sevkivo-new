package investigator

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/delivery-plus/obs-agent/internal/metrics"
)

const maxIncidentBody = 16 << 10

type Server struct {
	cfg      Config
	engine   *Engine
	log      *slog.Logger
	registry *metrics.Registry
	ready    atomic.Bool
	active   chan struct{}
	server   *http.Server
}

func NewServer(cfg Config, engine *Engine, log *slog.Logger, registry *metrics.Registry) *Server {
	if log == nil {
		log = slog.Default()
	}
	if registry == nil {
		registry = metrics.New()
	}
	s := &Server{
		cfg:      cfg,
		engine:   engine,
		log:      log,
		registry: registry,
		active:   make(chan struct{}, cfg.MaxConcurrency),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.readiness)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("POST /api/v1/incidents", s.createIncident)
	mux.HandleFunc("GET /api/v1/incidents/{id}", s.getIncident)
	s.server = &http.Server{
		Addr:              cfg.Addr,
		Handler:           s.accessLog(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	return s
}

func (s *Server) Serve(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	s.ready.Store(true)
	errCh := make(chan error, 1)
	go func() {
		if err := s.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case <-ctx.Done():
		s.ready.Store(false)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.server.Shutdown(shutdownCtx)
	case err := <-errCh:
		s.ready.Store(false)
		return err
	}
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ok\n")
}

func (s *Server) readiness(w http.ResponseWriter, _ *http.Request) {
	if !s.ready.Load() {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ready\n")
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if err := s.registry.WritePrometheus(w); err != nil {
		s.log.Error("write investigator metrics", "err", err)
	}
}

func (s *Server) createIncident(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	if r.Header.Get("Content-Type") != "" && !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	if r.ContentLength > maxIncidentBody {
		http.Error(w, "incident request exceeds 16 KiB", http.StatusRequestEntityTooLarge)
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxIncidentBody)
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	var in Incident
	if err := dec.Decode(&in); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "incident request exceeds 16 KiB", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid incident JSON", http.StatusBadRequest)
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		http.Error(w, "request must contain exactly one JSON object", http.StatusBadRequest)
		return
	}
	if _, err := ValidateIncident(in, time.Now()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	case <-r.Context().Done():
		return
	default:
		http.Error(w, "investigator is at its concurrency limit", http.StatusServiceUnavailable)
		return
	}
	report, err := s.engine.Investigate(r.Context(), in)
	if err != nil {
		s.log.Error("investigation failed", "err", err)
		http.Error(w, "investigation could not be persisted or started", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	id := r.PathValue("id")
	if !safeIncidentID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	report, err := s.engine.Get(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) authorized(w http.ResponseWriter, r *http.Request) bool {
	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	provided := strings.TrimPrefix(header, prefix)
	if len(provided) != len(s.cfg.APIToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(s.cfg.APIToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.registry.Counter("ai_investigator_http_requests_total", "HTTP requests by route and status.", "route", routeLabel(r), "status", strconv.Itoa(rec.status)).Inc()
		s.log.Info("http request", "method", r.Method, "route", routeLabel(r), "status", rec.status, "duration_ms", time.Since(started).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func routeLabel(r *http.Request) string {
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/incidents" {
		return "POST /api/v1/incidents"
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/incidents/") {
		return "GET /api/v1/incidents/{id}"
	}
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics" {
		return r.Method + " " + r.URL.Path
	}
	return "other"
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Server) Close() { s.engine.Close() }

func Healthcheck(url string) error {
	if url == "" {
		url = "http://127.0.0.1:8080/readyz"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("investigator is not ready: " + strconv.Itoa(resp.StatusCode))
	}
	return nil
}
