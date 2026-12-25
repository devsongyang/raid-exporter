package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/devsongyang/raid-exporter/internal/model"
)

func TestParsePerccliOptimalWithBBU(t *testing.T) {
	data := readTestdata(t, "perccli", "optimal_with_bbu.json")
	snap, err := ParseMegaRAIDJSON("perccli", data)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Controllers) != 1 {
		t.Fatalf("controllers=%d", len(snap.Controllers))
	}
	c := snap.Controllers[0]
	if !c.Healthy {
		t.Fatal("controller should be healthy")
	}
	if !c.HasBBU || !c.BBUHealthy {
		t.Fatal("expected present healthy BBU")
	}
	if len(c.Virtuals) != 2 {
		t.Fatalf("vd=%d", len(c.Virtuals))
	}
	for _, vd := range c.Virtuals {
		if vd.State != model.VDOptimal {
			t.Fatalf("vd %s state=%v", vd.VD, vd.State)
		}
	}
	if len(c.Physicals) != 4 {
		t.Fatalf("pd=%d", len(c.Physicals))
	}
	for _, pd := range c.Physicals {
		if pd.Model != "" || pd.Serial != "" {
			t.Fatalf("PD LIST without model/serial must stay empty, got %#v", pd)
		}
		if pd.SizeText == "" || pd.SizeBytes == 0 {
			t.Fatalf("size missing on %#v", pd)
		}
		if pd.Model == c.Model {
			t.Fatalf("disk model copied from controller: %#v", pd)
		}
	}
}

func TestParseJBODUGood(t *testing.T) {
	data := readTestdata(t, "perccli", "jbod_ugood.json")
	snap, err := ParseMegaRAIDJSON("perccli", data)
	if err != nil {
		t.Fatal(err)
	}
	c := snap.Controllers[0]
	if c.HasBBU {
		t.Fatal("H330 N/A BBU must not emit HasBBU")
	}
	var jbod, ugood, ghs int
	for _, pd := range c.Physicals {
		if pd.Failed {
			t.Fatalf("pd %s:%s must not be failed (state=%s)", pd.Enclosure, pd.Slot, pd.RawState)
		}
		if !pd.Online {
			t.Fatalf("pd %s:%s should be online (state=%s)", pd.Enclosure, pd.Slot, pd.RawState)
		}
		if pd.Model != "" || pd.Serial != "" {
			t.Fatalf("pd %s:%s model=%q serial=%q", pd.Enclosure, pd.Slot, pd.Model, pd.Serial)
		}
		switch pd.RawState {
		case "JBOD":
			jbod++
		case "UGood":
			ugood++
		case "GHS":
			ghs++
		}
	}
	if jbod != 8 || ugood != 1 || ghs != 1 {
		t.Fatalf("jbod=%d ugood=%d ghs=%d", jbod, ugood, ghs)
	}
}

func TestParseStorcliDegradedFailedMissing(t *testing.T) {
	data := readTestdata(t, "storcli", "degraded_failed_missing.json")
	snap, err := ParseMegaRAIDJSON("storcli", data)
	if err != nil {
		t.Fatal(err)
	}
	c := snap.Controllers[0]
	if c.Healthy {
		t.Fatal("Needs Attention should not be healthy")
	}
	var optl, dgrd, ofln int
	for _, vd := range c.Virtuals {
		switch vd.State {
		case model.VDOptimal:
			optl++
		case model.VDDegraded:
			dgrd++
		case model.VDOffline:
			ofln++
		}
	}
	if optl != 1 || dgrd != 1 || ofln != 1 {
		t.Fatalf("vd states optl=%d dgrd=%d ofln=%d", optl, dgrd, ofln)
	}
	var failed, missing, rebuild int
	for _, pd := range c.Physicals {
		if pd.Failed {
			failed++
		}
		if pd.Missing {
			missing++
		}
		if pd.Rebuild {
			rebuild++
		}
	}
	if failed != 1 || missing != 1 || rebuild != 1 {
		t.Fatalf("pd failed=%d missing=%d rebuild=%d", failed, missing, rebuild)
	}
	bySlot := map[string]model.PhysicalDisk{}
	for _, pd := range c.Physicals {
		bySlot[pd.Slot] = pd
		if pd.Model == c.Model || pd.Serial == "CTRLSN9361" {
			t.Fatalf("controller identity copied onto disk %#v", pd)
		}
	}
	ubad := bySlot["2"]
	if ubad.Model != "ST2000NM0033" || ubad.Serial != "Z4Z0UBAD02" || ubad.SizeText != "1.745 TB" {
		t.Fatalf("failed disk identity %#v", ubad)
	}
	if ubad.SizeBytes != parseSizeBytes("1.745 TB") || ubad.SizeBytes == parseSizeBytes("1.819 TB") {
		t.Fatalf("failed disk size overwritten: %v", ubad.SizeBytes)
	}
	miss := bySlot["3"]
	if miss.Model != "ST2000NM0043" || miss.Serial != "" || miss.SizeText != "1.745 TB" || !miss.Missing {
		t.Fatalf("missing disk identity %#v", miss)
	}
	// PD LIST model is the truncated form; Device attributes Model Number is longer.
	ssd := bySlot["0"]
	if ssd.Model != "SAMSUNG MZ7LM480HCHP-00005" || ssd.Serial != "S3E0SSD000" {
		t.Fatalf("truncated model not upgraded: %#v", ssd)
	}
}

func TestParsePerccliUBUnspDegraded(t *testing.T) {
	data := readTestdata(t, "perccli", "ubunsp_degraded.json")
	snap, err := ParseMegaRAIDJSON("perccli", data)
	if err != nil {
		t.Fatal(err)
	}
	c := snap.Controllers[0]
	if len(c.Virtuals) != 1 || c.Virtuals[0].State != model.VDDegraded {
		t.Fatalf("vd=%v", c.Virtuals)
	}
	if len(c.Physicals) != 15 {
		t.Fatalf("pd=%d", len(c.Physicals))
	}

	bySlot := map[string]model.PhysicalDisk{}
	for _, pd := range c.Physicals {
		bySlot[pd.Slot] = pd
	}

	ub := bySlot["1"]
	if ub.RawState != "UBUnsp" || ub.Online || !ub.Failed || ub.Missing || ub.Rebuild {
		t.Fatalf("UBUnsp slot: %#v", ub)
	}
	if ub.SizeBytes != 0 || ub.SizeText != "0 KB" {
		t.Fatalf("UBUnsp size bytes=%v text=%q", ub.SizeBytes, ub.SizeText)
	}
	if ub.Model != "AL15SEB060NY" || ub.Serial != "W4A0UBUNSP01" {
		t.Fatalf("UBUnsp identity %#v", ub)
	}
	if ub.Model == c.Model || ub.Serial == "CTRLNODE04" {
		t.Fatalf("controller identity copied onto UBUnsp disk %#v controller=%q", ub, c.Model)
	}
	miss := bySlot["3"]
	if miss.Model != "AL15SEB060NY" || miss.Serial != "" || miss.SizeText != "558.375 GB" || !miss.Missing {
		t.Fatalf("missing disk identity %#v", miss)
	}
	shield := bySlot["12"]
	if shield.Serial != "W4A0CBSHLD12" || shield.Model != "AL15SEB060NY" || !shield.Failed {
		t.Fatalf("shielded disk identity %#v", shield)
	}
	if bySlot["0"].Serial != "" || bySlot["0"].Model != "AL15SEB060NY" {
		t.Fatalf("online disk without a detail block %#v", bySlot["0"])
	}

	want := []struct {
		slot                             string
		online, failed, missing, rebuild bool
	}{
		{"0", true, false, false, false},   // Onln
		{"2", false, true, false, false},   // UGUnsp
		{"3", false, false, true, false},   // Msng
		{"4", true, false, false, false},   // UGood, DG=F
		{"5", true, false, false, false},   // JBOD
		{"6", true, false, false, false},   // GHS
		{"7", true, false, false, false},   // DHS
		{"8", false, true, false, false},   // Frgn
		{"9", false, true, false, false},   // UGShld
		{"10", false, true, false, false},  // CFShld
		{"11", false, true, false, false},  // HSPShld
		{"12", false, true, false, false},  // CBShld
		{"13", true, false, false, true},   // Rbld
		{"14", false, false, false, false}, // Cpybck
	}
	for _, tc := range want {
		pd := bySlot[tc.slot]
		if pd.Online != tc.online || pd.Failed != tc.failed || pd.Missing != tc.missing || pd.Rebuild != tc.rebuild {
			t.Fatalf("slot %s state %s: online=%v failed=%v missing=%v rebuild=%v",
				tc.slot, pd.RawState, pd.Online, pd.Failed, pd.Missing, pd.Rebuild)
		}
	}
}

func TestParseMegaRAIDDirectAttachDetail(t *testing.T) {
	const raw = `{
	  "Controllers": [{
	    "Command Status": {"Controller": 0, "Status": "Success"},
	    "Response Data": {
	      "Basics": {"Controller": 0, "Model": "PERC H330", "Serial Number": "CTRLONLY"},
	      "Status": {"Controller Status": "Optimal"},
	      "PD LIST": [
	        {"EID:Slt": " :4", "State": "Onln", "Med": "SSD", "Size": "100 GB", "Model": "MZ7KM"}
	      ],
	      "Drive /c0/s4 - Detailed Information": {
	        "Drive /c0/s4 Device attributes": {
	          "SN": "DIRECTSN",
	          "Model Number": "MZ7KM120HAGR-00005",
	          "Raw size": "120 GB"
	        }
	      },
	      "Drive /c0/s99 - Detailed Information": {
	        "Drive /c0/s99 Device attributes": {"SN": "NOTINLIST", "Model Number": "GHOST"}
	      }
	    }
	  }]
	}`
	snap, err := ParseMegaRAIDJSON("perccli", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Controllers[0].Physicals) != 1 {
		t.Fatalf("detail-only drives must not be added: %+v", snap.Controllers[0].Physicals)
	}
	pd := snap.Controllers[0].Physicals[0]
	if pd.Enclosure != "" || pd.Slot != "4" {
		t.Fatalf("enclosure/slot = %q/%q", pd.Enclosure, pd.Slot)
	}
	if pd.Model != "MZ7KM120HAGR-00005" || pd.Serial != "DIRECTSN" || pd.SizeText != "100 GB" {
		t.Fatalf("identity %#v", pd)
	}
	if pd.SizeBytes != parseSizeBytes("100 GB") {
		t.Fatalf("size bytes = %v", pd.SizeBytes)
	}
	if pd.Serial == "CTRLONLY" || pd.Model == "PERC H330" {
		t.Fatalf("controller identity leaked: %#v", pd)
	}
}

func TestParseMegaRAIDBadJSON(t *testing.T) {
	if _, err := ParseMegaRAIDJSON("perccli", []byte("not-json")); err == nil {
		t.Fatal("expected error")
	}
}

func readTestdata(t *testing.T, parts ...string) []byte {
	t.Helper()
	path := filepath.Join(append([]string{"..", "..", "testdata"}, parts...)...)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
