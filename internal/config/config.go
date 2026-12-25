package config

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config holds runtime settings from flags and environment variables.
type Config struct {
	ListenAddress   string
	MetricsPath     string
	PercCLIPath     string
	StorCLIPath     string
	ArcconfPath     string
	CommandTimeout  time.Duration
	MinScrapeInterval time.Duration
}

// Load parses flags and environment overrides.
func Load(args []string) (*Config, error) {
	fs := flag.NewFlagSet("raid-exporter", flag.ContinueOnError)
	cfg := &Config{}

	listen := fs.String("web.listen-address", envOr("RAID_EXPORTER_LISTEN_ADDRESS", "0.0.0.0:9641"), "Address to listen on for web interface and telemetry")
	metricsPath := fs.String("web.telemetry-path", envOr("RAID_EXPORTER_METRICS_PATH", "/metrics"), "Path under which to expose metrics")
	perc := fs.String("perccli.path", envOr("RAID_EXPORTER_PERCCLI_PATH", ""), "Override path to perccli binary")
	stor := fs.String("storcli.path", envOr("RAID_EXPORTER_STORCLI_PATH", ""), "Override path to storcli binary")
	arc := fs.String("arcconf.path", envOr("RAID_EXPORTER_ARCCONF_PATH", ""), "Override path to arcconf binary")
	timeout := fs.Duration("collector.timeout", envDuration("RAID_EXPORTER_TIMEOUT", 30*time.Second), "Timeout for vendor CLI read-only queries")
	interval := fs.Duration("collector.min-interval", envDuration("RAID_EXPORTER_MIN_INTERVAL", 45*time.Second), "Minimum interval between CLI scrapes; cached metrics are served in between")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	cfg.ListenAddress = *listen
	cfg.MetricsPath = *metricsPath
	cfg.PercCLIPath = *perc
	cfg.StorCLIPath = *stor
	cfg.ArcconfPath = *arc
	cfg.CommandTimeout = *timeout
	cfg.MinScrapeInterval = *interval

	if cfg.CommandTimeout <= 0 {
		return nil, fmt.Errorf("collector.timeout must be > 0")
	}
	if cfg.MinScrapeInterval < 0 {
		return nil, fmt.Errorf("collector.min-interval must be >= 0")
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if secs, err := strconv.Atoi(v); err == nil {
		return time.Duration(secs) * time.Second
	}
	return fallback
}
