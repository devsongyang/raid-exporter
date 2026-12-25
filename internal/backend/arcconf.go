package backend

import (
	"bufio"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/devsongyang/raid-exporter/internal/model"
)

var (
	reControllerID     = regexp.MustCompile(`(?i)Controller\s+#?\s*(\d+)`)
	reControllersFound = regexp.MustCompile(`(?i)Controllers?\s+found\s*:\s*(\d+)`)
	// Whole-line headers only. A field such as "Logical Device name : Logical Drive 1"
	// or an array summary ("Logical 0 : Optimal ... Logical Drive 1") is not a new VD.
	reLogicalDevice  = regexp.MustCompile(`(?i)^Logical\s+(?:device|drive)\s+(?:number\s+)?(\d+)\s*$`)
	rePhysicalDevice = regexp.MustCompile(`(?i)^(?:Device|Physical\s+device)\s+#?\s*(\d+)\s*$`)
	reChannelID      = regexp.MustCompile(`(?i)Reported\s+Channel,Device(?:\(T:L\))?\s*:\s*(\d+)\s*,\s*(\d+)`)
	reEnclosureSlot  = regexp.MustCompile(`(?i)Enclosure\s*(?:ID|/Device)?\s*:\s*(\d+).*?(?:Slot|Device)\s*:\s*(\d+)`)
)

// ParseArcconfList extracts controller IDs from `arcconf LIST` output.
func ParseArcconfList(data []byte) ([]string, error) {
	text := string(data)
	ids := []string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		if m := reControllerID.FindStringSubmatch(line); len(m) == 2 {
			if !seen[m[1]] {
				seen[m[1]] = true
				ids = append(ids, m[1])
			}
		}
	}
	if len(ids) == 0 {
		if m := reControllersFound.FindStringSubmatch(text); len(m) == 2 {
			n, _ := strconv.Atoi(m[1])
			for i := 1; i <= n; i++ {
				ids = append(ids, strconv.Itoa(i))
			}
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no controllers found in arcconf LIST output")
	}
	return ids, nil
}

// ParseArcconfGetConfig parses `arcconf GETCONFIG <id> AL` text into a controller.
// AD-only output still parses (controller, no disks) so older captures keep working.
func ParseArcconfGetConfig(tool, controllerID string, data []byte) (*model.Controller, error) {
	ctrl := &model.Controller{
		ID:     controllerID,
		Vendor: "Microchip",
	}

	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	// Live SmartPQI reports are much wider than the default 64KiB token limit.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	section := ""
	var currentVD *model.VirtualDisk
	var currentPD *model.PhysicalDisk
	skipPD := false
	ctrlStatus := ""
	bbuStatus := ""

	flushVD := func() {
		if currentVD != nil {
			ctrl.Virtuals = append(ctrl.Virtuals, *currentVD)
			currentVD = nil
		}
	}
	flushPD := func() {
		if currentPD != nil && !skipPD {
			online, failed, missing, rebuild := model.MapPhysicalDiskState(currentPD.RawState)
			currentPD.Online = online
			currentPD.Failed = failed
			currentPD.Missing = missing
			currentPD.Rebuild = rebuild
			if currentPD.Enclosure == "" {
				currentPD.Enclosure = "0"
			}
			ctrl.Physicals = append(ctrl.Physicals, *currentPD)
		}
		currentPD = nil
		skipPD = false
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)

		switch {
		case strings.Contains(lower, "controller information"):
			flushVD()
			flushPD()
			section = "controller"
			continue
		case strings.Contains(lower, "logical device") && strings.Contains(lower, "information"):
			flushVD()
			flushPD()
			section = "logical"
			continue
		case strings.Contains(lower, "physical device information"):
			flushVD()
			flushPD()
			section = "physical"
			continue
		}

		// Enclosure-services devices share the "Device #N" header with disks.
		// Drop the whole device so it is not exported as a physical disk.
		if currentPD != nil && strings.Contains(lower, "enclosure services") {
			skipPD = true
			continue
		}

		if m := reLogicalDevice.FindStringSubmatch(line); len(m) == 2 && section != "physical" {
			flushVD()
			flushPD()
			section = "logical"
			currentVD = &model.VirtualDisk{
				Controller: controllerID,
				DG:         "0",
				VD:         m[1],
			}
			continue
		}
		if m := rePhysicalDevice.FindStringSubmatch(line); len(m) == 2 {
			flushVD()
			flushPD()
			section = "physical"
			currentPD = &model.PhysicalDisk{
				Controller: controllerID,
				Slot:       m[1],
				Enclosure:  "0",
			}
			continue
		}

		key, val, ok := splitKeyVal(line)
		if !ok {
			continue
		}
		k := strings.ToLower(key)

		switch section {
		case "controller", "":
			switch {
			case strings.Contains(k, "controller model") || k == "model":
				ctrl.Model = val
			case strings.Contains(k, "firmware") && ctrl.Firmware == "":
				ctrl.Firmware = val
			case strings.Contains(k, "controller status") || k == "status":
				ctrlStatus = val
			case k == "vendor" || k == "vendor id":
				// "Subsystem Vendor ID" is the board OEM and must not replace
				// the controller Vendor ID.
				ctrl.Vendor = val
			case arcconfBBUStatusKey(k):
				bbuStatus = val
			}
		case "logical":
			if currentVD == nil {
				continue
			}
			switch {
			case strings.Contains(k, "raid level"):
				currentVD.RAIDLevel = normalizeRAIDLevel("RAID" + stripNonAlnum(val))
				if strings.HasPrefix(strings.ToUpper(val), "RAID") {
					currentVD.RAIDLevel = normalizeRAIDLevel(val)
				}
			case strings.Contains(k, "status of logical") || k == "status":
				currentVD.State = model.MapVirtualDiskState(val)
			case k == "size" || k == "capacity":
				// Stripe-unit size, full stripe size, and member block size are not the LD capacity.
				currentVD.SizeBytes = parseSizeBytes(val)
			case strings.Contains(k, "disk group") || k == "array":
				currentVD.DG = val
			}
		case "physical":
			if currentPD == nil || skipPD {
				continue
			}
			switch {
			case k == "state":
				currentPD.RawState = val
			case k == "model":
				// Disk model. "Controller Model" is handled in the controller section.
				currentPD.Model = val
			case k == "serial number" || k == "serial" || k == "sn":
				currentPD.Serial = val
			case k == "ssd" && (strings.EqualFold(val, "yes") || strings.EqualFold(val, "true")):
				currentPD.Media = "SSD"
			case (strings.Contains(k, "transfer speed") || strings.Contains(k, "media")) && currentPD.Media == "":
				currentPD.Media = val
			case k == "total size":
				currentPD.SizeText = val
				currentPD.SizeBytes = parseSizeBytes(val)
			case k == "size" && currentPD.SizeBytes == 0:
				if currentPD.SizeText == "" {
					currentPD.SizeText = val
				}
				currentPD.SizeBytes = parseSizeBytes(val)
			case strings.Contains(k, "reported channel"):
				if m := reChannelID.FindStringSubmatch(line); len(m) == 3 {
					currentPD.Enclosure = m[1]
					currentPD.Slot = m[2]
				}
			case strings.Contains(k, "enclosure") && !strings.Contains(k, "services"):
				if m := reEnclosureSlot.FindStringSubmatch(line); len(m) == 3 {
					currentPD.Enclosure = m[1]
					currentPD.Slot = m[2]
				} else if currentPD.Enclosure == "0" || currentPD.Enclosure == "" {
					currentPD.Enclosure = val
				}
			}
		}
	}
	flushVD()
	flushPD()
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("arcconf getconfig for controller %s: %w", controllerID, err)
	}

	if ctrl.Model == "" && ctrlStatus == "" && len(ctrl.Virtuals) == 0 && len(ctrl.Physicals) == 0 {
		return nil, fmt.Errorf("empty arcconf getconfig for controller %s", controllerID)
	}
	ctrl.Healthy = model.ControllerHealthy(ctrlStatus)
	if ctrlStatus == "" && len(ctrl.Virtuals) > 0 {
		// If all VDs optimal and none offline, treat controller as healthy.
		allOpt := true
		for _, vd := range ctrl.Virtuals {
			if vd.State != model.VDOptimal {
				allOpt = false
				break
			}
		}
		ctrl.Healthy = allOpt
	}
	if model.HasBBUPresent(bbuStatus) {
		ctrl.HasBBU = true
		ctrl.BBUHealthy = model.BBUHealthy(bbuStatus)
	}
	return ctrl, nil
}

// ParseArcconfSnapshot builds a snapshot from list IDs and per-controller configs.
func ParseArcconfSnapshot(configs map[string][]byte) (*model.Snapshot, error) {
	snap := &model.Snapshot{Tool: "arcconf"}
	for id, data := range configs {
		ctrl, err := ParseArcconfGetConfig("arcconf", id, data)
		if err != nil {
			continue
		}
		snap.Controllers = append(snap.Controllers, *ctrl)
	}
	if len(snap.Controllers) == 0 {
		return nil, fmt.Errorf("no arcconf controllers parsed")
	}
	return snap, nil
}

// arcconfBBUStatusKey reports controller backup-power status fields.
// "No-Battery Write Cache" and "Battery/Capacitor Pack Count" are not status.
func arcconfBBUStatusKey(k string) bool {
	switch k {
	case "battery/backup status", "battery status", "backup unit status", "backup power status", "bbu status", "cachevault status":
		return true
	default:
		return false
	}
}

func splitKeyVal(line string) (key, val string, ok bool) {
	idx := strings.Index(line, ":")
	if idx <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:idx])
	val = strings.TrimSpace(line[idx+1:])
	if key == "" {
		return "", "", false
	}
	return key, val, true
}

func stripNonAlnum(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
