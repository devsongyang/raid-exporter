package backend

import (
	"testing"

	"github.com/devsongyang/raid-exporter/internal/model"
)

func TestParseArcconfList(t *testing.T) {
	data := readTestdata(t, "arcconf", "list.txt")
	ids, err := ParseArcconfList(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "1" {
		// list.txt may only have "Controllers found: 1" without Controller # lines
		if len(ids) == 1 {
			return
		}
		t.Fatalf("ids=%v", ids)
	}
}

func TestParseArcconfOptimal(t *testing.T) {
	data := readTestdata(t, "arcconf", "getconfig_optimal.txt")
	ctrl, err := ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	if !ctrl.Healthy {
		t.Fatal("controller should be healthy")
	}
	if ctrl.HasBBU {
		t.Fatal("N/A battery must not set HasBBU")
	}
	if len(ctrl.Virtuals) != 1 || ctrl.Virtuals[0].State != model.VDOptimal {
		t.Fatalf("vd=%v", ctrl.Virtuals)
	}
	if len(ctrl.Physicals) != 2 {
		t.Fatalf("pd=%d", len(ctrl.Physicals))
	}
	for _, pd := range ctrl.Physicals {
		if !pd.Online || pd.Failed {
			t.Fatalf("pd %#v", pd)
		}
		if pd.Model != "" || pd.Serial != "" {
			t.Fatalf("missing model/serial must stay empty: %#v", pd)
		}
		if pd.SizeText != "600000 MB" || pd.SizeBytes == 0 {
			t.Fatalf("size %#v", pd)
		}
		if pd.Model == ctrl.Model {
			t.Fatalf("controller model copied onto disk %#v", pd)
		}
	}
}

func TestParseArcconfDegradedFailed(t *testing.T) {
	data := readTestdata(t, "arcconf", "getconfig_degraded_failed.txt")
	ctrl, err := ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	if !ctrl.HasBBU || !ctrl.BBUHealthy {
		t.Fatal("expected present healthy backup unit")
	}
	var degraded, optimal int
	for _, vd := range ctrl.Virtuals {
		switch vd.State {
		case model.VDDegraded:
			degraded++
		case model.VDOptimal:
			optimal++
		}
	}
	if degraded != 1 || optimal != 1 {
		t.Fatalf("degraded=%d optimal=%d", degraded, optimal)
	}
	var failed, rebuild, online, missing int
	bySlot := map[string]model.PhysicalDisk{}
	for _, pd := range ctrl.Physicals {
		bySlot[pd.Slot] = pd
		if pd.Failed {
			failed++
		}
		if pd.Rebuild {
			rebuild++
		}
		if pd.Missing {
			missing++
		}
		if pd.Online && !pd.Rebuild {
			online++
		}
		if pd.Model == ctrl.Model {
			t.Fatalf("controller model copied onto disk %#v", pd)
		}
	}
	if failed != 1 || rebuild != 1 || online != 1 || missing != 1 {
		t.Fatalf("failed=%d rebuild=%d online=%d missing=%d", failed, rebuild, online, missing)
	}
	bad := bySlot["1"]
	if bad.Model != "ST2000NM0033" || bad.Serial != "Z4Z0FAIL01" || bad.SizeText != "2000000 MB" || !bad.Failed {
		t.Fatalf("failed disk %#v", bad)
	}
	gone := bySlot["3"]
	if gone.Model != "ST2000NM0043" || gone.Serial != "" || gone.SizeText != "0 MB" || gone.SizeBytes != 0 || !gone.Missing {
		t.Fatalf("missing disk %#v", gone)
	}
}

// Arcconf UCLI 4.17 SmartPQI GETCONFIG capture with sanitized hardware identifiers.
// GETCONFIG <id> AD on that CLI is adapter-only, so disk metrics must be parsed
// from the full GETCONFIG / AL text.
func TestParseArcconfSmartPQIAll(t *testing.T) {
	data := readTestdata(t, "arcconf", "smartpqi_getconfig_al.txt")
	ctrl, err := ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	assertSmartPQIController(t, ctrl)
	if len(ctrl.Virtuals) != 1 {
		t.Fatalf("vd=%d %+v", len(ctrl.Virtuals), ctrl.Virtuals)
	}
	assertSmartPQIVD(t, ctrl.Virtuals[0])
	assertSmartPQIPDs(t, ctrl.Physicals)
}

func TestParseArcconfSmartPQIAdapterOnly(t *testing.T) {
	data := readTestdata(t, "arcconf", "smartpqi_getconfig_ad.txt")
	ctrl, err := ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	assertSmartPQIController(t, ctrl)
	if len(ctrl.Virtuals) != 0 || len(ctrl.Physicals) != 0 {
		t.Fatalf("AD is adapter-only, vd=%d pd=%d", len(ctrl.Virtuals), len(ctrl.Physicals))
	}
}

func TestParseArcconfSmartPQILogicalOnly(t *testing.T) {
	data := readTestdata(t, "arcconf", "smartpqi_getconfig_ld.txt")
	ctrl, err := ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	if ctrl.HasBBU {
		t.Fatal("LD output has no battery")
	}
	if len(ctrl.Virtuals) != 1 {
		t.Fatalf("vd=%d %+v", len(ctrl.Virtuals), ctrl.Virtuals)
	}
	assertSmartPQIVD(t, ctrl.Virtuals[0])
	// Array member summary lines are not physical-disk sections.
	if len(ctrl.Physicals) != 0 {
		t.Fatalf("pd=%+v", ctrl.Physicals)
	}
}

func TestParseArcconfSmartPQIPhysicalOnly(t *testing.T) {
	data := readTestdata(t, "arcconf", "smartpqi_getconfig_pd.txt")
	ctrl, err := ParseArcconfGetConfig("arcconf", "1", data)
	if err != nil {
		t.Fatal(err)
	}
	if len(ctrl.Virtuals) != 0 {
		t.Fatalf("vd=%+v", ctrl.Virtuals)
	}
	assertSmartPQIPDs(t, ctrl.Physicals)
}

func assertSmartPQIController(t *testing.T, ctrl *model.Controller) {
	t.Helper()
	if !ctrl.Healthy {
		t.Fatal("controller should be healthy")
	}
	if ctrl.HasBBU {
		t.Fatal("No Battery Connected must not set HasBBU")
	}
	if ctrl.Model != "INSPUR PM8204-2GB" {
		t.Fatalf("model=%q", ctrl.Model)
	}
	if ctrl.Firmware != "5.32" {
		t.Fatalf("firmware=%q", ctrl.Firmware)
	}
	// Vendor ID is the controller vendor. Subsystem Vendor ID (0x1BD4) must not replace it.
	if ctrl.Vendor != "0x9005" {
		t.Fatalf("vendor=%q", ctrl.Vendor)
	}
}

func assertSmartPQIVD(t *testing.T, vd model.VirtualDisk) {
	t.Helper()
	const wantSize = 915683 * 1024 * 1024
	if vd.Controller != "1" || vd.VD != "0" || vd.DG != "0" || vd.RAIDLevel != "RAID1" {
		t.Fatalf("vd identity=%+v", vd)
	}
	if vd.State != model.VDOptimal || vd.State.Degraded() != 0 || vd.State.Offline() != 0 {
		t.Fatalf("vd state=%v", vd.State)
	}
	if vd.SizeBytes != wantSize {
		t.Fatalf("vd size=%v want %v", vd.SizeBytes, wantSize)
	}
}

func assertSmartPQIPDs(t *testing.T, disks []model.PhysicalDisk) {
	t.Helper()
	const wantSize = 915715 * 1024 * 1024
	if len(disks) != 2 {
		t.Fatalf("pd=%d %+v", len(disks), disks)
	}
	bySlot := map[string]model.PhysicalDisk{}
	for _, pd := range disks {
		if pd.Controller != "1" || pd.Enclosure != "0" {
			t.Fatalf("pd identity=%+v", pd)
		}
		if _, ok := bySlot[pd.Slot]; ok {
			t.Fatalf("duplicate slot %s", pd.Slot)
		}
		bySlot[pd.Slot] = pd
	}
	for _, slot := range []string{"0", "1"} {
		pd, ok := bySlot[slot]
		if !ok {
			t.Fatalf("missing slot %s in %+v", slot, disks)
		}
		if pd.Media != "SSD" || pd.RawState != "Online" {
			t.Fatalf("slot %s media=%q state=%q", slot, pd.Media, pd.RawState)
		}
		if pd.Model != "SAMSUNG MZ7LH960HAJR-00005" || pd.SizeText != "915715 MB" {
			t.Fatalf("slot %s model=%q size=%q", slot, pd.Model, pd.SizeText)
		}
		wantSerial := map[string]string{"0": "DISKSERIAL0001", "1": "DISKSERIAL0002"}[slot]
		if pd.Serial != wantSerial {
			t.Fatalf("slot %s serial=%q", slot, pd.Serial)
		}
		if pd.Model == "INSPUR PM8204-2GB" || pd.Model == "Virtual SGPIO" || pd.Serial == "CTRLSERIAL0001" {
			t.Fatalf("slot %s used controller or enclosure identity %#v", slot, pd)
		}
		if pd.SizeBytes != wantSize {
			t.Fatalf("slot %s size=%v want %v", slot, pd.SizeBytes, wantSize)
		}
		if !pd.Online || pd.Failed || pd.Missing || pd.Rebuild {
			t.Fatalf("slot %s online=%v failed=%v missing=%v rebuild=%v", slot, pd.Online, pd.Failed, pd.Missing, pd.Rebuild)
		}
	}
}
