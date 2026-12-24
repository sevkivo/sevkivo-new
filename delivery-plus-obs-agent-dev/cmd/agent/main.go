// Command agent is the Delivery Plus observability agent.
//
//	agent              run the agent (configured by OBS_* environment variables)
//	agent healthcheck  probe the local /readyz endpoint (for container healthchecks)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/delivery-plus/obs-agent/internal/config"
	"github.com/delivery-plus/obs-agent/internal/pipeline"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() { os.Exit(run()) }

func run() int {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		return healthcheck()
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:\n"+err.Error())
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}))
	log.Info("starting obs-agent", "version", version)
	log.Info("configuration", "summary", cfg.Summary())

	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		log.Error("cannot create state dir", "dir", cfg.StateDir, "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := pipeline.Run(ctx, cfg, log, version); err != nil {
		log.Error("agent failed", "err", err)
		return 1
	}
	return 0
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

func healthcheck() int {
	addr := os.Getenv("OBS_HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9464"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/readyz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}
