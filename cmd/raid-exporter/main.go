package main

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/devsongyang/raid-exporter/internal/backend"
	"github.com/devsongyang/raid-exporter/internal/collector"
	"github.com/devsongyang/raid-exporter/internal/config"
	cmdexec "github.com/devsongyang/raid-exporter/internal/exec"
)

// version is overridden at link time via -ldflags.
var version = "dev"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		logger.Error("config error", "err", err)
		os.Exit(2)
	}

	runner := cmdexec.New(cfg.CommandTimeout)
	b := backend.Detect(runner, backend.Paths{
		PercCLI: cfg.PercCLIPath,
		StorCLI: cfg.StorCLIPath,
		Arcconf: cfg.ArcconfPath,
	})
	if b == nil {
		logger.Warn("no perccli/storcli/arcconf found; listening with degraded metrics")
	} else {
		logger.Info("selected RAID backend", "tool", b.Name())
	}

	col := collector.New(b, runner, cfg.MinScrapeInterval, cfg.CommandTimeout, version, logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	mux := http.NewServeMux()
	mux.Handle(cfg.MetricsPath, promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("raid-exporter\n"))
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	logger.Info("starting raid-exporter", "listen", cfg.ListenAddress, "metrics", cfg.MetricsPath, "version", version)
	if err := http.ListenAndServe(cfg.ListenAddress, mux); err != nil {
		logger.Error("http server failed", "err", err)
		os.Exit(1)
	}
}
