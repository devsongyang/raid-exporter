package collector

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/devsongyang/raid-exporter/internal/backend"
	cmdexec "github.com/devsongyang/raid-exporter/internal/exec"
	"github.com/devsongyang/raid-exporter/internal/model"
)

// Collector implements prometheus.Collector with cached scrapes.
type Collector struct {
	backend     backend.Backend
	runner      *cmdexec.Runner
	minInterval time.Duration
	timeout     time.Duration
	version     string
	logger      *slog.Logger

	mu           sync.Mutex
	lastSuccess  *model.Snapshot
	lastOK       bool
	lastTool     string
	lastDuration time.Duration
	lastScrapeAt time.Time
	lastError    error
}

// New creates a Collector. backend may be nil (no tool detected).
func New(b backend.Backend, runner *cmdexec.Runner, minInterval, timeout time.Duration, version string, logger *slog.Logger) *Collector {
	if logger == nil {
		logger = slog.Default()
	}
	tool := "none"
	if b != nil {
		tool = b.Name()
	}
	return &Collector{
		backend:     b,
		runner:      runner,
		minInterval: minInterval,
		timeout:     timeout,
		version:     version,
		logger:      logger,
		lastTool:    tool,
	}
}

func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	prometheus.DescribeByCollect(c, ch)
}

func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	snap, ok, tool, dur := c.scrape()

	ch <- prometheus.MustNewConstMetric(
		prometheus.NewDesc("raid_exporter_build_info", "Build information of raid-exporter", []string{"version"}, nil),
		prometheus.GaugeValue, 1, c.version,
	)
	ch <- prometheus.MustNewConstMetric(
		prometheus.NewDesc("raid_scrape_ok", "1 if the latest read-only controller query succeeded", []string{"tool"}, nil),
		prometheus.GaugeValue, boolToFloat(ok), tool,
	)
	ch <- prometheus.MustNewConstMetric(
		prometheus.NewDesc("raid_scrape_duration_seconds", "Duration of the latest controller query", []string{"tool"}, nil),
		prometheus.GaugeValue, dur.Seconds(), tool,
	)

	if snap == nil {
		return
	}
	for _, ctrl := range snap.Controllers {
		ch <- prometheus.MustNewConstMetric(
			prometheus.NewDesc("raid_controller_info", "RAID controller information", []string{"controller", "vendor", "model", "firmware", "package", "tool"}, nil),
			prometheus.GaugeValue, 1, ctrl.ID, ctrl.Vendor, ctrl.Model, ctrl.Firmware, ctrl.Package, tool,
		)
		ch <- prometheus.MustNewConstMetric(
			prometheus.NewDesc("raid_controller_healthy", "1 if controller status is Optimal/OK", []string{"controller", "tool"}, nil),
			prometheus.GaugeValue, boolToFloat(ctrl.Healthy), ctrl.ID, tool,
		)
		if ctrl.HasBBU {
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_controller_bbu_healthy", "1 if BBU/Cachevault is healthy (only emitted when present)", []string{"controller", "tool"}, nil),
				prometheus.GaugeValue, boolToFloat(ctrl.BBUHealthy), ctrl.ID, tool,
			)
		}
		for _, vd := range ctrl.Virtuals {
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_virtual_disk_info", "Virtual disk information", []string{"controller", "dg", "vd", "raid_level", "tool"}, nil),
				prometheus.GaugeValue, 1, vd.Controller, vd.DG, vd.VD, vd.RAIDLevel, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_virtual_disk_size_bytes", "Virtual disk size in bytes", []string{"controller", "dg", "vd", "tool"}, nil),
				prometheus.GaugeValue, vd.SizeBytes, vd.Controller, vd.DG, vd.VD, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_virtual_disk_optimal", "1 if virtual disk is optimal", []string{"controller", "dg", "vd", "tool"}, nil),
				prometheus.GaugeValue, vd.State.Optimal(), vd.Controller, vd.DG, vd.VD, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_virtual_disk_degraded", "1 if virtual disk is degraded", []string{"controller", "dg", "vd", "tool"}, nil),
				prometheus.GaugeValue, vd.State.Degraded(), vd.Controller, vd.DG, vd.VD, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_virtual_disk_offline", "1 if virtual disk is offline/failed", []string{"controller", "dg", "vd", "tool"}, nil),
				prometheus.GaugeValue, vd.State.Offline(), vd.Controller, vd.DG, vd.VD, tool,
			)
		}
		for _, pd := range ctrl.Physicals {
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_physical_disk_info", "Physical disk information. model and serial are empty when the CLI omits them. size is the vendor size string.", []string{"controller", "enclosure", "slot", "media", "state", "model", "serial", "size", "tool"}, nil),
				prometheus.GaugeValue, 1, pd.Controller, pd.Enclosure, pd.Slot, pd.Media, pd.RawState, pd.Model, pd.Serial, pd.SizeText, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_physical_disk_size_bytes", "Physical disk size in bytes", []string{"controller", "enclosure", "slot", "tool"}, nil),
				prometheus.GaugeValue, pd.SizeBytes, pd.Controller, pd.Enclosure, pd.Slot, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_physical_disk_online", "1 if physical disk is online/healthy (incl. JBOD/UGood/hotspare)", []string{"controller", "enclosure", "slot", "tool"}, nil),
				prometheus.GaugeValue, boolToFloat(pd.Online), pd.Controller, pd.Enclosure, pd.Slot, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_physical_disk_failed", "1 if physical disk is failed or unusable (UBad, Offln, UBUnsp, UGUnsp, foreign, shielded)", []string{"controller", "enclosure", "slot", "tool"}, nil),
				prometheus.GaugeValue, boolToFloat(pd.Failed), pd.Controller, pd.Enclosure, pd.Slot, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_physical_disk_missing", "1 if physical disk is missing (Miss, Msng, or Missing)", []string{"controller", "enclosure", "slot", "tool"}, nil),
				prometheus.GaugeValue, boolToFloat(pd.Missing), pd.Controller, pd.Enclosure, pd.Slot, tool,
			)
			ch <- prometheus.MustNewConstMetric(
				prometheus.NewDesc("raid_physical_disk_rebuild", "1 if physical disk is rebuilding", []string{"controller", "enclosure", "slot", "tool"}, nil),
				prometheus.GaugeValue, boolToFloat(pd.Rebuild), pd.Controller, pd.Enclosure, pd.Slot, tool,
			)
		}
	}
}

func (c *Collector) scrape() (*model.Snapshot, bool, string, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if c.lastScrapeAt.IsZero() || now.Sub(c.lastScrapeAt) >= c.minInterval {
		c.doScrapeLocked(now)
	}
	return c.lastSuccess, c.lastOK, c.lastTool, c.lastDuration
}

func (c *Collector) doScrapeLocked(now time.Time) {
	c.lastScrapeAt = now
	tool := "none"
	if c.backend == nil {
		c.lastOK = false
		c.lastTool = tool
		c.lastDuration = 0
		c.lastError = nil
		c.logger.Warn("no RAID CLI backend detected; exporting raid_scrape_ok=0")
		return
	}
	tool = c.backend.Name()
	c.lastTool = tool

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	start := time.Now()
	snap, err := c.backend.Collect(ctx)
	c.lastDuration = time.Since(start)
	if err != nil {
		c.lastOK = false
		c.lastError = err
		c.logger.Error("raid scrape failed", "tool", tool, "err", err, "duration", c.lastDuration)
		// Keep previous successful snapshot metrics if any; scrape_ok still 0.
		return
	}
	c.lastSuccess = snap
	c.lastOK = true
	c.lastError = nil
}

func boolToFloat(v bool) float64 {
	if v {
		return 1
	}
	return 0
}
