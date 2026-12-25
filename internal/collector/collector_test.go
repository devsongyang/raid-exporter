package collector

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/devsongyang/raid-exporter/internal/backend"
	cmdexec "github.com/devsongyang/raid-exporter/internal/exec"
	"github.com/devsongyang/raid-exporter/internal/model"
)

func TestCollectorNoBackend(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New(nil, cmdexec.New(time.Second), 0, time.Second, "test", logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var scrapeOK *dto.MetricFamily
	for _, mf := range mfs {
		if mf.GetName() == "raid_scrape_ok" {
			scrapeOK = mf
		}
	}
	if scrapeOK == nil || len(scrapeOK.Metric) != 1 {
		t.Fatalf("raid_scrape_ok missing: %#v", scrapeOK)
	}
	m := scrapeOK.Metric[0]
	if m.GetGauge().GetValue() != 0 {
		t.Fatalf("expected scrape_ok=0, got %v", m.GetGauge().GetValue())
	}
	tool := ""
	for _, lp := range m.GetLabel() {
		if lp.GetName() == "tool" {
			tool = lp.GetValue()
		}
	}
	if tool != "none" {
		t.Fatalf("tool=%q", tool)
	}
}

type staticBackend struct {
	snap *model.Snapshot
}

func (s staticBackend) Name() string { return s.snap.Tool }

func (s staticBackend) Collect(context.Context) (*model.Snapshot, error) {
	return s.snap, nil
}

func TestUBUnspPhysicalDiskMetricsAlertable(t *testing.T) {
	data, err := os.ReadFile("../../testdata/perccli/ubunsp_degraded.json")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := backend.ParseMegaRAIDJSON("perccli", data)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New(staticBackend{snap}, cmdexec.New(time.Second), 0, time.Second, "test", logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}

	// node-04 shape: RAID1 member in UBUnsp must page the physical-disk
	// failed alert. The virtual disk stays degraded, not offline.
	if got := gaugeValue(t, mfs, "raid_physical_disk_failed", map[string]string{"slot": "1"}); got != 1 {
		t.Fatalf("UBUnsp raid_physical_disk_failed=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_physical_disk_online", map[string]string{"slot": "1"}); got != 0 {
		t.Fatalf("UBUnsp raid_physical_disk_online=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_physical_disk_missing", map[string]string{"slot": "1"}); got != 0 {
		t.Fatalf("UBUnsp raid_physical_disk_missing=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_physical_disk_info", map[string]string{
		"slot": "1", "state": "UBUnsp", "model": "AL15SEB060NY", "serial": "W4A0UBUNSP01", "size": "0 KB",
	}); got != 1 {
		t.Fatalf("UBUnsp info=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_physical_disk_size_bytes", map[string]string{"slot": "1"}); got != 0 {
		t.Fatalf("UBUnsp size_bytes=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_controller_info", map[string]string{"model": "PERC H730P Mini"}); got != 1 {
		t.Fatalf("controller model=%v", got)
	}
	miss := metricLabels(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "3", "state": "Msng"})
	if _, ok := miss["model"]; !ok {
		t.Fatal("model label missing")
	}
	if _, ok := miss["serial"]; !ok {
		t.Fatal("empty serial label was dropped")
	}
	if miss["model"] != "AL15SEB060NY" || miss["serial"] != "" || miss["size"] != "558.375 GB" {
		t.Fatalf("missing disk labels %#v", miss)
	}
	if got := gaugeValue(t, mfs, "raid_physical_disk_missing", map[string]string{"slot": "3"}); got != 1 {
		t.Fatalf("Msng raid_physical_disk_missing=%v", got)
	}
	infoCount := 0
	for _, mf := range mfs {
		if mf.GetName() != "raid_physical_disk_info" {
			continue
		}
		infoCount = len(mf.Metric)
		for _, m := range mf.Metric {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "model" && lp.GetValue() == "PERC H730P Mini" {
					t.Fatal("physical disk model reused the controller model")
				}
				if lp.GetName() == "serial" && lp.GetValue() == "CTRLNODE04" {
					t.Fatal("physical disk serial reused the controller serial")
				}
			}
		}
	}
	if infoCount != 15 {
		t.Fatalf("physical disk series=%d", infoCount)
	}
	ubLine := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "1", "state": "UBUnsp"}))
	if ubLine != `raid_physical_disk_info{controller="0",enclosure="32",media="HDD",model="AL15SEB060NY",serial="W4A0UBUNSP01",size="0 KB",slot="1",state="UBUnsp",tool="perccli"} 1` {
		t.Fatalf("UBUnsp line=%s", ubLine)
	}
	missLine := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "3", "state": "Msng"}))
	if missLine != `raid_physical_disk_info{controller="0",enclosure="32",media="HDD",model="AL15SEB060NY",serial="",size="558.375 GB",slot="3",state="Msng",tool="perccli"} 1` {
		t.Fatalf("missing line=%s", missLine)
	}
	sizeLine := expositionLine("raid_physical_disk_size_bytes", findMetric(t, mfs, "raid_physical_disk_size_bytes", map[string]string{"slot": "1"}))
	if sizeLine != `raid_physical_disk_size_bytes{controller="0",enclosure="32",slot="1",tool="perccli"} 0` {
		t.Fatalf("size line=%s", sizeLine)
	}
	for _, slot := range []string{"4", "5", "6", "7"} {
		if got := gaugeValue(t, mfs, "raid_physical_disk_online", map[string]string{"slot": slot}); got != 1 {
			t.Fatalf("slot %s online=%v", slot, got)
		}
		if got := gaugeValue(t, mfs, "raid_physical_disk_failed", map[string]string{"slot": slot}); got != 0 {
			t.Fatalf("slot %s failed=%v", slot, got)
		}
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_degraded", map[string]string{"vd": "0"}); got != 1 {
		t.Fatalf("vd degraded=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_offline", map[string]string{"vd": "0"}); got != 0 {
		t.Fatalf("vd offline=%v", got)
	}
}

func gaugeValue(t *testing.T, mfs []*dto.MetricFamily, name string, want map[string]string) float64 {
	t.Helper()
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.Metric {
			if !labelsMatch(m, want) {
				continue
			}
			if m.GetGauge() == nil {
				t.Fatalf("%s has no gauge", name)
			}
			return m.GetGauge().GetValue()
		}
	}
	t.Fatalf("metric %s labels %v not found", name, want)
	return 0
}

func findMetric(t *testing.T, mfs []*dto.MetricFamily, name string, want map[string]string) *dto.Metric {
	t.Helper()
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.Metric {
			if labelsMatch(m, want) {
				return m
			}
		}
	}
	t.Fatalf("metric %s labels %v not found", name, want)
	return nil
}

func expositionLine(name string, m *dto.Metric) string {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('{')
	for i, lp := range m.GetLabel() {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `%s="%s"`, lp.GetName(), lp.GetValue())
	}
	fmt.Fprintf(&b, "} %g", m.GetGauge().GetValue())
	return b.String()
}

func metricLabels(t *testing.T, mfs []*dto.MetricFamily, name string, want map[string]string) map[string]string {
	t.Helper()
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.Metric {
			if !labelsMatch(m, want) {
				continue
			}
			got := map[string]string{}
			for _, lp := range m.GetLabel() {
				got[lp.GetName()] = lp.GetValue()
			}
			return got
		}
	}
	t.Fatalf("metric %s labels %v not found", name, want)
	return nil
}

func labelsMatch(m *dto.Metric, want map[string]string) bool {
	got := map[string]string{}
	for _, lp := range m.GetLabel() {
		got[lp.GetName()] = lp.GetValue()
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

func TestReadOnlyArgsDoNotMutate(t *testing.T) {
	for _, tool := range []string{"perccli", "storcli", "arcconf-list"} {
		args, err := cmdexec.ReadOnlyArgs(tool)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.ToLower(strings.Join(args, " "))
		for _, bad := range []string{"fail", "delete", "locate", "blink", "rebuild", " set ", "add", "create"} {
			if strings.Contains(" "+joined+" ", " "+bad+" ") || strings.Contains(joined, bad+" ") {
				// allow "show" only; rebuild as subcommand must not appear
				if bad == "rebuild" && strings.Contains(joined, "rebuild") {
					t.Fatalf("%s args contain mutating token %q: %v", tool, bad, args)
				}
				if bad != "rebuild" && strings.Contains(joined, bad) {
					t.Fatalf("%s args contain mutating token %q: %v", tool, bad, args)
				}
			}
		}
	}
	cfgArgs := cmdexec.ArcconfGetConfigArgs("1")
	joined := strings.ToLower(strings.Join(cfgArgs, " "))
	if strings.Join(cfgArgs, " ") != "GETCONFIG 1 AL" {
		t.Fatalf("arcconf getconfig args = %v, want GETCONFIG 1 AL", cfgArgs)
	}
	if !strings.Contains(joined, "getconfig") {
		t.Fatalf("expected getconfig: %v", cfgArgs)
	}
}

func TestArcconfSmartPQIMetrics(t *testing.T) {
	data, err := os.ReadFile("../../testdata/arcconf/smartpqi_getconfig_al.txt")
	if err != nil {
		t.Fatal(err)
	}
	ctrl, err := backend.ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New(staticBackend{snap: &model.Snapshot{Tool: "arcconf", Controllers: []model.Controller{*ctrl}}}, cmdexec.New(time.Second), 0, time.Second, "test", logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() == "raid_controller_bbu_healthy" {
			t.Fatalf("absent battery emitted raid_controller_bbu_healthy")
		}
	}
	if got := gaugeValue(t, mfs, "raid_controller_healthy", map[string]string{"controller": "1"}); got != 1 {
		t.Fatalf("controller healthy=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_controller_info", map[string]string{"vendor": "0x9005", "model": "INSPUR PM8204-2GB"}); got != 1 {
		t.Fatalf("controller info=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_optimal", map[string]string{"vd": "0", "dg": "0"}); got != 1 {
		t.Fatalf("vd optimal=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_degraded", map[string]string{"vd": "0"}); got != 0 {
		t.Fatalf("vd degraded=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_offline", map[string]string{"vd": "0"}); got != 0 {
		t.Fatalf("vd offline=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_info", map[string]string{"vd": "0", "raid_level": "RAID1"}); got != 1 {
		t.Fatalf("vd info=%v", got)
	}
	if got := gaugeValue(t, mfs, "raid_virtual_disk_size_bytes", map[string]string{"vd": "0"}); got != 915683*1024*1024 {
		t.Fatalf("vd size=%v", got)
	}
	for _, slot := range []string{"0", "1"} {
		labels := map[string]string{"enclosure": "0", "slot": slot}
		if got := gaugeValue(t, mfs, "raid_physical_disk_online", labels); got != 1 {
			t.Fatalf("slot %s online=%v", slot, got)
		}
		if got := gaugeValue(t, mfs, "raid_physical_disk_failed", labels); got != 0 {
			t.Fatalf("slot %s failed=%v", slot, got)
		}
		if got := gaugeValue(t, mfs, "raid_physical_disk_missing", labels); got != 0 {
			t.Fatalf("slot %s missing=%v", slot, got)
		}
		if got := gaugeValue(t, mfs, "raid_physical_disk_rebuild", labels); got != 0 {
			t.Fatalf("slot %s rebuild=%v", slot, got)
		}
		info := metricLabels(t, mfs, "raid_physical_disk_info", map[string]string{"slot": slot, "media": "SSD", "state": "Online"})
		if info["model"] != "SAMSUNG MZ7LH960HAJR-00005" || info["size"] != "915715 MB" {
			t.Fatalf("slot %s info=%#v", slot, info)
		}
		wantSerial := map[string]string{"0": "DISKSERIAL0001", "1": "DISKSERIAL0002"}[slot]
		if _, ok := info["serial"]; !ok || info["serial"] != wantSerial {
			t.Fatalf("slot %s serial=%#v", slot, info)
		}
		if info["model"] == "INSPUR PM8204-2GB" || info["serial"] == "CTRLSERIAL0001" {
			t.Fatalf("slot %s reused controller identity %#v", slot, info)
		}
		if slot == "0" {
			line := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "0"}))
			if line != `raid_physical_disk_info{controller="1",enclosure="0",media="SSD",model="SAMSUNG MZ7LH960HAJR-00005",serial="DISKSERIAL0001",size="915715 MB",slot="0",state="Online",tool="arcconf"} 1` {
				t.Fatalf("arcconf line=%s", line)
			}
		}
	}
	pdCount := 0
	for _, mf := range mfs {
		if mf.GetName() == "raid_physical_disk_info" {
			pdCount = len(mf.Metric)
		}
	}
	if pdCount != 2 {
		t.Fatalf("physical disk series=%d", pdCount)
	}
}

func TestStorcliFailedAndMissingDiskInfo(t *testing.T) {
	data, err := os.ReadFile("../../testdata/storcli/degraded_failed_missing.json")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := backend.ParseMegaRAIDJSON("storcli", data)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New(staticBackend{snap}, cmdexec.New(time.Second), 0, time.Second, "test", logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	failed := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "2", "state": "UBad"}))
	if failed != `raid_physical_disk_info{controller="0",enclosure="252",media="HDD",model="ST2000NM0033",serial="Z4Z0UBAD02",size="1.745 TB",slot="2",state="UBad",tool="storcli"} 1` {
		t.Fatalf("failed line=%s", failed)
	}
	missing := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "3", "state": "Miss"}))
	if missing != `raid_physical_disk_info{controller="0",enclosure="252",media="HDD",model="ST2000NM0043",serial="",size="1.745 TB",slot="3",state="Miss",tool="storcli"} 1` {
		t.Fatalf("missing line=%s", missing)
	}
	if gaugeValue(t, mfs, "raid_physical_disk_failed", map[string]string{"slot": "2"}) != 1 {
		t.Fatal("UBad failed gauge")
	}
	if gaugeValue(t, mfs, "raid_physical_disk_size_bytes", map[string]string{"slot": "2"}) == 0 {
		t.Fatal("failed disk size was dropped")
	}
}

func TestArcconfFailedAndMissingDiskInfo(t *testing.T) {
	data, err := os.ReadFile("../../testdata/arcconf/getconfig_degraded_failed.txt")
	if err != nil {
		t.Fatal(err)
	}
	ctrl, err := backend.ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New(staticBackend{snap: &model.Snapshot{Tool: "arcconf", Controllers: []model.Controller{*ctrl}}}, cmdexec.New(time.Second), 0, time.Second, "test", logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	failed := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "1", "state": "Failed"}))
	if failed != `raid_physical_disk_info{controller="1",enclosure="1",media="",model="ST2000NM0033",serial="Z4Z0FAIL01",size="2000000 MB",slot="1",state="Failed",tool="arcconf"} 1` {
		t.Fatalf("failed line=%s", failed)
	}
	missing := expositionLine("raid_physical_disk_info", findMetric(t, mfs, "raid_physical_disk_info", map[string]string{"slot": "3", "state": "Missing"}))
	if missing != `raid_physical_disk_info{controller="1",enclosure="1",media="",model="ST2000NM0043",serial="",size="0 MB",slot="3",state="Missing",tool="arcconf"} 1` {
		t.Fatalf("missing line=%s", missing)
	}
	if gaugeValue(t, mfs, "raid_physical_disk_failed", map[string]string{"slot": "1"}) != 1 {
		t.Fatal("failed gauge")
	}
	if gaugeValue(t, mfs, "raid_physical_disk_missing", map[string]string{"slot": "3"}) != 1 {
		t.Fatal("missing gauge")
	}
	if gaugeValue(t, mfs, "raid_physical_disk_size_bytes", map[string]string{"slot": "3"}) != 0 {
		t.Fatal("missing disk size was invented")
	}
	if gaugeValue(t, mfs, "raid_controller_info", map[string]string{"model": "Adaptec SmartRAID 3154-8i"}) != 1 {
		t.Fatal("controller model changed")
	}
}

func TestEmptyModelStillExportsPhysicalDisk(t *testing.T) {
	data, err := os.ReadFile("../../testdata/perccli/optimal_with_bbu.json")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := backend.ParseMegaRAIDJSON("perccli", data)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New(staticBackend{snap}, cmdexec.New(time.Second), 0, time.Second, "test", logger)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, mf := range mfs {
		if mf.GetName() != "raid_physical_disk_info" {
			continue
		}
		n = len(mf.Metric)
		for _, m := range mf.Metric {
			got := map[string]string{}
			for _, lp := range m.GetLabel() {
				got[lp.GetName()] = lp.GetValue()
			}
			if _, ok := got["model"]; !ok {
				t.Fatal("model label missing")
			}
			if _, ok := got["serial"]; !ok {
				t.Fatal("serial label missing")
			}
			if got["model"] != "" || got["serial"] != "" {
				t.Fatalf("expected empty identity, got %#v", got)
			}
			if got["size"] == "" {
				t.Fatalf("size label empty: %#v", got)
			}
			if m.GetGauge().GetValue() != 1 {
				t.Fatalf("info value=%v", m.GetGauge().GetValue())
			}
		}
	}
	if n != 4 {
		t.Fatalf("physical disk series=%d", n)
	}
}
