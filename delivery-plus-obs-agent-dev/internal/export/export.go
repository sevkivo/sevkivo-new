// Package export sends logs and agent metrics to an OTLP/HTTP endpoint
// (JSON encoding) over TLS or mTLS, authenticating with a bearer token.
package export

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
)

// StatusError is a non-2xx answer from the endpoint.
type StatusError struct {
	Code       int
	Body       string
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("otlp endpoint answered %d: %s", e.Code, e.Body)
}

// Permanent reports whether retrying the same payload cannot help.
// 401/403 are treated as retryable so a rotated credential can recover
// without losing data; the failures stay visible in the metrics.
func (e *StatusError) Permanent() bool {
	switch {
	case e.Code == http.StatusRequestTimeout, e.Code == http.StatusTooManyRequests,
		e.Code == http.StatusUnauthorized, e.Code == http.StatusForbidden:
		return false
	case e.Code >= 400 && e.Code < 500:
		return true
	}
	return false
}

type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// IsPermanent reports whether err should not be retried.
func IsPermanent(err error) bool {
	var pe permanentError
	if errors.As(err, &pe) {
		return true
	}
	var se *StatusError
	return errors.As(err, &se) && se.Permanent()
}

type Exporter struct {
	cfg        config.OTLP
	client     *http.Client
	logsURL    string
	metricsURL string
	token      tokenSource
}

func New(cfg config.OTLP) (*Exporter, error) {
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        4,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	if strings.HasPrefix(cfg.Endpoint, "https://") {
		tc, err := tlsConfig(cfg)
		if err != nil {
			return nil, err
		}
		tr.TLSClientConfig = tc
	}
	base := strings.TrimRight(cfg.Endpoint, "/")
	return &Exporter{
		cfg:        cfg,
		client:     &http.Client{Transport: tr, Timeout: cfg.Timeout},
		logsURL:    base + "/v1/logs",
		metricsURL: base + "/v1/metrics",
		token:      tokenSource{static: cfg.Token, file: cfg.TokenFile},
	}, nil
}

// Close releases idle connections. The Exporter must not be used afterwards.
func (e *Exporter) Close() { e.client.CloseIdleConnections() }

func tlsConfig(cfg config.OTLP) (*tls.Config, error) {
	tc := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read OBS_OTLP_CA_FILE: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("OBS_OTLP_CA_FILE %s contains no valid certificates", cfg.CAFile)
		}
		tc.RootCAs = pool
	}
	if cfg.CertFile != "" {
		// Fail fast on a bad pair, then reload on every handshake so a
		// renewed client certificate is picked up without a restart.
		if _, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile); err != nil {
			return nil, fmt.Errorf("load client certificate: %w", err)
		}
		tc.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			c, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
			if err != nil {
				return nil, err
			}
			return &c, nil
		}
	}
	return tc, nil
}

// ExportLogs sends one batch. It makes a single attempt; wrap it in Retry.
func (e *Exporter) ExportLogs(ctx context.Context, recs []model.Record) error {
	body, err := EncodeLogs(recs)
	if err != nil {
		return permanentError{err}
	}
	return e.post(ctx, e.logsURL, body)
}

// ExportMetrics sends a snapshot of the agent's own metrics (single attempt).
func (e *Exporter) ExportMetrics(ctx context.Context, samples []metrics.Sample, res map[string]string, start time.Time) error {
	body, err := EncodeMetrics(samples, res, start, time.Now())
	if err != nil {
		return permanentError{err}
	}
	return e.post(ctx, e.metricsURL, body)
}

func (e *Exporter) post(ctx context.Context, url string, body []byte) error {
	payload := body
	if e.cfg.Gzip {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write(body); err != nil {
			return permanentError{err}
		}
		if err := zw.Close(); err != nil {
			return permanentError{err}
		}
		payload = buf.Bytes()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return permanentError{err}
	}
	req.Header.Set("Content-Type", "application/json")
	if e.cfg.Gzip {
		req.Header.Set("Content-Encoding", "gzip")
	}
	tok, err := e.token.get()
	if err != nil {
		return fmt.Errorf("read token: %w", err) // retryable: the file may appear later
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	se := &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if secs, err := strconv.Atoi(s); err == nil && secs > 0 {
			se.RetryAfter = time.Duration(secs) * time.Second
		} else if at, err := http.ParseTime(s); err == nil {
			if d := time.Until(at); d > 0 {
				se.RetryAfter = d
			}
		}
	}
	return se
}

// Retry calls fn until it succeeds, fails permanently, ctx ends, or
// p.RetryMax retries were used (0 = no limit). Waits grow exponentially from
// p.RetryInitial up to p.RetryMaxBackoff, with jitter. onRetry may be nil.
func Retry(ctx context.Context, p config.Delivery, fn func() error, onRetry func(attempt int, err error, wait time.Duration)) error {
	backoff := p.RetryInitial
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || IsPermanent(err) {
			return err
		}
		if p.RetryMax > 0 && attempt >= p.RetryMax {
			return err
		}
		half := backoff / 2
		wait := half + time.Duration(rand.Int63n(int64(half)+1))
		var se *StatusError
		if errors.As(err, &se) && se.RetryAfter > wait {
			wait = se.RetryAfter
		}
		if wait > p.RetryMaxBackoff {
			wait = p.RetryMaxBackoff
		}
		if onRetry != nil {
			onRetry(attempt+1, err, wait)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
		if backoff *= 2; backoff > p.RetryMaxBackoff {
			backoff = p.RetryMaxBackoff
		}
	}
}

// tokenSource returns a static token, or the contents of a file that is
// re-read when its modification time changes (credential rotation).
type tokenSource struct {
	static string
	file   string

	mu     sync.Mutex
	cached string
	mtime  time.Time
	size   int64
}

func (t *tokenSource) get() (string, error) {
	if t.file == "" {
		return t.static, nil
	}
	fi, err := os.Stat(t.file)
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cached != "" && fi.ModTime().Equal(t.mtime) && fi.Size() == t.size {
		return t.cached, nil
	}
	b, err := os.ReadFile(t.file)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", fmt.Errorf("token file %s is empty", t.file)
	}
	t.cached, t.mtime, t.size = tok, fi.ModTime(), fi.Size()
	return tok, nil
}
