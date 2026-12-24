package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/delivery-plus/obs-agent/internal/investigator"
	"github.com/delivery-plus/obs-agent/internal/metrics"
)

func main() { os.Exit(run()) }

func run() int {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := investigator.Healthcheck(os.Getenv("INVESTIGATOR_HEALTH_URL")); err != nil {
			fmt.Fprintln(os.Stderr, "healthcheck:", err)
			return 1
		}
		return 0
	}
	cfg, err := investigator.LoadConfigFromEnvironment()
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:\n"+err.Error())
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	store, err := investigator.NewFileStore(cfg.StoreDir)
	if err != nil {
		log.Error("cannot initialize investigation store", "err", err)
		return 1
	}
	if err := store.RecoverInterrupted(); err != nil {
		log.Error("cannot recover investigation state", "err", err)
		return 1
	}
	registry := metrics.New()
	engine := investigator.NewEngine(cfg, store, log, registry)
	server := investigator.NewServer(cfg, engine, log, registry)
	defer server.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Serve(ctx); err != nil {
		log.Error("investigator server failed", "err", err)
		return 1
	}
	return 0
}
