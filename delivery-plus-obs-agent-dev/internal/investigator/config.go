package investigator

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr             string
	APIToken         string
	LokiURL          string
	PrometheusURL    string
	StoreDir         string
	AIProvider       string
	AIModel          string
	AIAPIKey         string
	AIBaseURL        string
	AIRequestTimeout time.Duration
	DataTimeout      time.Duration
	MaxConcurrency   int
	MaxInputRecords  int
	MaxOutputTokens  int
}

func LoadConfig(getenv func(string) string) (Config, error) {
	var errs []error
	value := func(key, fallback string) string {
		if s := strings.TrimSpace(getenv(key)); s != "" {
			return s
		}
		return fallback
	}
	duration := func(key string, fallback time.Duration) time.Duration {
		s := strings.TrimSpace(getenv(key))
		if s == "" {
			return fallback
		}
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive duration", key))
			return fallback
		}
		return d
	}
	integer := func(key string, fallback, min, max int) int {
		s := strings.TrimSpace(getenv(key))
		if s == "" {
			return fallback
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < min || n > max {
			errs = append(errs, fmt.Errorf("%s must be between %d and %d", key, min, max))
			return fallback
		}
		return n
	}

	c := Config{
		Addr:             value("INVESTIGATOR_ADDR", "0.0.0.0:8080"),
		APIToken:         value("INVESTIGATOR_API_TOKEN", ""),
		LokiURL:          strings.TrimRight(value("LOKI_URL", "http://loki:3100"), "/"),
		PrometheusURL:    strings.TrimRight(value("PROMETHEUS_URL", "http://prometheus:9090"), "/"),
		StoreDir:         value("INVESTIGATOR_STORE_DIR", "/var/lib/ai-investigator"),
		AIProvider:       strings.ToLower(value("AI_PROVIDER", "")),
		AIModel:          value("AI_MODEL", ""),
		AIAPIKey:         value("AI_API_KEY", ""),
		AIBaseURL:        strings.TrimRight(value("AI_BASE_URL", "https://api.openai.com/v1"), "/"),
		AIRequestTimeout: duration("AI_REQUEST_TIMEOUT", 30*time.Second),
		DataTimeout:      duration("INVESTIGATOR_DATA_TIMEOUT", 8*time.Second),
		MaxConcurrency:   integer("INVESTIGATOR_MAX_CONCURRENCY", 4, 1, 32),
		MaxInputRecords:  integer("AI_MAX_INPUT_RECORDS", 200, 1, 500),
		MaxOutputTokens:  integer("AI_MAX_OUTPUT_TOKENS", 2000, 128, 8192),
	}
	if len(c.APIToken) < 32 {
		errs = append(errs, errors.New("INVESTIGATOR_API_TOKEN must be at least 32 characters"))
	}
	for key, raw := range map[string]string{"LOKI_URL": c.LokiURL, "PROMETHEUS_URL": c.PrometheusURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
			errs = append(errs, fmt.Errorf("%s must be an absolute http(s) URL without user information", key))
		}
	}
	if c.AIProvider != "" {
		if c.AIProvider != "openai-compatible" {
			errs = append(errs, errors.New("AI_PROVIDER must be empty or openai-compatible"))
		}
		if c.AIModel == "" || c.AIAPIKey == "" {
			errs = append(errs, errors.New("AI_MODEL and AI_API_KEY are required when AI_PROVIDER is configured"))
		}
		u, err := url.Parse(c.AIBaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
			errs = append(errs, errors.New("AI_BASE_URL must be an absolute http(s) URL without user information"))
		}
	}
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return c, nil
}

func LoadConfigFromEnvironment() (Config, error) {
	return LoadConfig(os.Getenv)
}
