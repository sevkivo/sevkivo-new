// Package config loads the agent configuration from environment variables
// (12-factor style). Secrets are only ever read from the environment or from
// files, never from command-line flags.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type OTLP struct {
	Endpoint   string
	Insecure   bool // allow plain http:// (development only)
	CAFile     string
	CertFile   string
	KeyFile    string
	ServerName string
	Token      string
	TokenFile  string // re-read when it changes, so credentials can be rotated
	Gzip       bool
	Timeout    time.Duration
}

type Delivery struct {
	BatchSize       int
	BatchTimeout    time.Duration
	QueueSize       int
	QueuePolicy     string // "block" or "drop_newest"
	RetryMax        int    // retries after the first attempt; 0 = retry until shutdown
	RetryInitial    time.Duration
	RetryMaxBackoff time.Duration
	ShutdownTimeout time.Duration
}

type Config struct {
	LogLevel string
	HTTPAddr string

	// MetricsInterval is how often agent self-metrics are pushed over OTLP.
	MetricsInterval time.Duration

	// Source: Docker json-file logs.
	LogRoot         string
	StartAt         string // "end" or "beginning" (only for files with no checkpoint seen at startup)
	IncludeServices []string
	ExcludeServices []string
	ScanInterval    time.Duration
	PollInterval    time.Duration
	MaxLineBytes    int

	StateDir           string
	CheckpointInterval time.Duration

	Environment  string
	HostName     string
	RedactEmails bool

	OTLP     OTLP
	Delivery Delivery
}

// Load reads the configuration using getenv (os.Getenv in production).
func Load(getenv func(string) string) (Config, error) {
	l := &loader{get: getenv}

	host, _ := os.Hostname()
	c := Config{
		LogLevel: l.str("OBS_LOG_LEVEL", "info"),
		HTTPAddr: l.str("OBS_HTTP_ADDR", "127.0.0.1:9464"),

		MetricsInterval: l.dur("OBS_METRICS_INTERVAL", 15*time.Second),

		LogRoot:         l.str("OBS_LOG_ROOT", "/var/lib/docker/containers"),
		StartAt:         l.str("OBS_START_AT", "end"),
		IncludeServices: l.list("OBS_INCLUDE_SERVICES", ""),
		ExcludeServices: l.list("OBS_EXCLUDE_SERVICES", "obs-agent"),
		ScanInterval:    l.dur("OBS_SCAN_INTERVAL", 5*time.Second),
		PollInterval:    l.dur("OBS_POLL_INTERVAL", 250*time.Millisecond),
		MaxLineBytes:    l.integer("OBS_MAX_LINE_BYTES", 256*1024),

		StateDir:           l.str("OBS_STATE_DIR", "/var/lib/obs-agent"),
		CheckpointInterval: l.dur("OBS_CHECKPOINT_INTERVAL", 5*time.Second),

		Environment:  l.str("OBS_ENVIRONMENT", "dev"),
		HostName:     l.str("OBS_HOST_NAME", host),
		RedactEmails: l.boolean("OBS_REDACT_EMAILS", true),

		OTLP: OTLP{
			Endpoint:   l.str("OBS_OTLP_ENDPOINT", ""),
			Insecure:   l.boolean("OBS_OTLP_INSECURE", false),
			CAFile:     l.str("OBS_OTLP_CA_FILE", ""),
			CertFile:   l.str("OBS_OTLP_CLIENT_CERT_FILE", ""),
			KeyFile:    l.str("OBS_OTLP_CLIENT_KEY_FILE", ""),
			ServerName: l.str("OBS_OTLP_SERVER_NAME", ""),
			Token:      l.str("OBS_OTLP_TOKEN", ""),
			TokenFile:  l.str("OBS_OTLP_TOKEN_FILE", ""),
			Gzip:       l.boolean("OBS_OTLP_GZIP", true),
			Timeout:    l.dur("OBS_EXPORT_TIMEOUT", 10*time.Second),
		},
		Delivery: Delivery{
			BatchSize:       l.integer("OBS_BATCH_SIZE", 512),
			BatchTimeout:    l.dur("OBS_BATCH_TIMEOUT", 2*time.Second),
			QueueSize:       l.integer("OBS_QUEUE_SIZE", 8192),
			QueuePolicy:     l.str("OBS_QUEUE_POLICY", "block"),
			RetryMax:        l.integer("OBS_RETRY_MAX", 0),
			RetryInitial:    l.dur("OBS_RETRY_INITIAL", 500*time.Millisecond),
			RetryMaxBackoff: l.dur("OBS_RETRY_MAX_BACKOFF", 30*time.Second),
			ShutdownTimeout: l.dur("OBS_SHUTDOWN_TIMEOUT", 15*time.Second),
		},
	}
	c.validate(l)
	if err := errors.Join(l.errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c *Config) validate(l *loader) {
	fail := func(format string, args ...any) { l.errs = append(l.errs, fmt.Errorf(format, args...)) }

	if c.OTLP.Endpoint == "" {
		fail("OBS_OTLP_ENDPOINT is required")
	} else if u, err := url.Parse(c.OTLP.Endpoint); err != nil || u.Host == "" {
		fail("OBS_OTLP_ENDPOINT is not a valid URL: %q", c.OTLP.Endpoint)
	} else {
		switch u.Scheme {
		case "https":
		case "http":
			if !c.OTLP.Insecure {
				fail("OBS_OTLP_ENDPOINT uses http://; use https:// or set OBS_OTLP_INSECURE=true (development only)")
			}
		default:
			fail("OBS_OTLP_ENDPOINT must start with https:// (or http:// with OBS_OTLP_INSECURE=true)")
		}
	}
	if (c.OTLP.CertFile == "") != (c.OTLP.KeyFile == "") {
		fail("OBS_OTLP_CLIENT_CERT_FILE and OBS_OTLP_CLIENT_KEY_FILE must be set together")
	}
	if c.StartAt != "end" && c.StartAt != "beginning" {
		fail("OBS_START_AT must be \"end\" or \"beginning\"")
	}
	if c.Delivery.QueuePolicy != "block" && c.Delivery.QueuePolicy != "drop_newest" {
		fail("OBS_QUEUE_POLICY must be \"block\" or \"drop_newest\"")
	}
	if c.Delivery.RetryMax < 0 {
		fail("OBS_RETRY_MAX must not be negative (0 = retry until shutdown)")
	}
	// Slices, not maps, so the errors come out in a stable order.
	for _, p := range []struct {
		key string
		val int
	}{
		{"OBS_BATCH_SIZE", c.Delivery.BatchSize},
		{"OBS_QUEUE_SIZE", c.Delivery.QueueSize},
		{"OBS_MAX_LINE_BYTES", c.MaxLineBytes},
	} {
		if p.val <= 0 {
			fail("%s must be positive", p.key)
		}
	}
	for _, p := range []struct {
		key string
		val time.Duration
	}{
		{"OBS_SCAN_INTERVAL", c.ScanInterval},
		{"OBS_POLL_INTERVAL", c.PollInterval},
		{"OBS_BATCH_TIMEOUT", c.Delivery.BatchTimeout},
		{"OBS_EXPORT_TIMEOUT", c.OTLP.Timeout},
		{"OBS_RETRY_INITIAL", c.Delivery.RetryInitial},
		{"OBS_RETRY_MAX_BACKOFF", c.Delivery.RetryMaxBackoff},
		{"OBS_SHUTDOWN_TIMEOUT", c.Delivery.ShutdownTimeout},
		{"OBS_CHECKPOINT_INTERVAL", c.CheckpointInterval},
		{"OBS_METRICS_INTERVAL", c.MetricsInterval},
	} {
		if p.val <= 0 {
			fail("%s must be positive", p.key)
		}
	}
}

// Summary returns a human-readable description with secrets masked.
func (c Config) Summary() string {
	mask := func(s string) string {
		if s == "" {
			return "(unset)"
		}
		return "(set)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "otlp.endpoint=%s insecure=%v gzip=%v ca_file=%q mtls=%v token=%s token_file=%q\n",
		c.OTLP.Endpoint, c.OTLP.Insecure, c.OTLP.Gzip, c.OTLP.CAFile, c.OTLP.CertFile != "", mask(c.OTLP.Token), c.OTLP.TokenFile)
	fmt.Fprintf(&b, "source=docker-files root=%s start_at=%s include=%v exclude=%v\n", c.LogRoot, c.StartAt, c.IncludeServices, c.ExcludeServices)
	fmt.Fprintf(&b, "delivery batch=%d/%s queue=%d(%s) retry_max=%d shutdown=%s\n",
		c.Delivery.BatchSize, c.Delivery.BatchTimeout, c.Delivery.QueueSize, c.Delivery.QueuePolicy, c.Delivery.RetryMax, c.Delivery.ShutdownTimeout)
	fmt.Fprintf(&b, "env=%s host=%s state_dir=%s http=%s", c.Environment, c.HostName, c.StateDir, c.HTTPAddr)
	return b.String()
}

type loader struct {
	get  func(string) string
	errs []error
}

func (l *loader) str(key, def string) string {
	if v := strings.TrimSpace(l.get(key)); v != "" {
		return v
	}
	return def
}

func (l *loader) dur(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(l.get(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: invalid duration %q", key, v))
		return def
	}
	return d
}

func (l *loader) integer(key string, def int) int {
	v := strings.TrimSpace(l.get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: invalid integer %q", key, v))
		return def
	}
	return n
}

func (l *loader) boolean(key string, def bool) bool {
	v := strings.TrimSpace(l.get(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: invalid boolean %q", key, v))
		return def
	}
	return b
}

func (l *loader) list(key, def string) []string {
	v := l.str(key, def)
	if v == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
