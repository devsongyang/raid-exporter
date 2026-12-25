package backend

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/devsongyang/raid-exporter/internal/model"
)

// Drive /c0/e32/s1 - Detailed Information, or Drive /c0/s4 - Detailed Information
// when the disk is direct-attached and has no enclosure.
var reDriveDetail = regexp.MustCompile(`(?i)^Drive /c\d+(?:/e(\d+))?/s(\d+) - Detailed Information$`)

// ParseMegaRAIDJSON parses perccli/storcli `/cALL show all J` output.
func ParseMegaRAIDJSON(tool string, data []byte) (*model.Snapshot, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse megaraid json: %w", err)
	}
	controllersRaw, _ := root["Controllers"].([]any)
	if len(controllersRaw) == 0 {
		return nil, fmt.Errorf("no Controllers in megaraid json")
	}

	snap := &model.Snapshot{Tool: tool}
	for _, cRaw := range controllersRaw {
		cMap, ok := cRaw.(map[string]any)
		if !ok {
			continue
		}
		ctrl, err := parseMegaController(tool, cMap)
		if err != nil {
			// Keep other controllers; skip this one.
			continue
		}
		snap.Controllers = append(snap.Controllers, *ctrl)
	}
	if len(snap.Controllers) == 0 {
		return nil, fmt.Errorf("no parseable controllers in megaraid json")
	}
	return snap, nil
}

func parseMegaController(tool string, cMap map[string]any) (*model.Controller, error) {
	resp, _ := cMap["Response Data"].(map[string]any)
	if resp == nil {
		return nil, fmt.Errorf("missing Response Data")
	}

	basics, _ := resp["Basics"].(map[string]any)
	status, _ := resp["Status"].(map[string]any)
	version, _ := resp["Version"].(map[string]any)

	id := stringify(firstNonEmpty(
		basics["Controller ID"],
		basics["Controller"],
		cMap["Command Status"],
	))
	if id == "" {
		// Fall back to Command Status Controller field if nested.
		if cs, ok := cMap["Command Status"].(map[string]any); ok {
			id = stringify(cs["Controller"])
		}
	}
	if id == "" {
		id = "0"
	}

	ctrlStatus := stringify(firstNonEmpty(status["Controller Status"], status["Status"]))
	modelName := stringify(firstNonEmpty(basics["Model"], basics["Product Name"], basics["Controller Model"]))
	vendor := "Broadcom"
	if tool == "perccli" || strings.Contains(strings.ToUpper(modelName), "PERC") {
		vendor = "Dell"
	}

	ctrl := &model.Controller{
		ID:       id,
		Vendor:   vendor,
		Model:    modelName,
		Firmware: stringify(firstNonEmpty(version["Firmware Version"], version["Firmware Version Package"], basics["Firmware Version"])),
		Package:  stringify(firstNonEmpty(version["Firmware Package Build"], version["Package Build"], version["Driver Version"])),
		Healthy:  model.ControllerHealthy(ctrlStatus),
	}

	// BBU / Cachevault — only emit when present.
	bbuStatus := ""
	if bbu, ok := resp["BBU_Info"].(map[string]any); ok {
		bbuStatus = stringify(firstNonEmpty(bbu["Status"], bbu["BBU Status"], bbu["State"]))
	}
	if bbuStatus == "" {
		if cv, ok := resp["Cachevault_Info"].(map[string]any); ok {
			bbuStatus = stringify(firstNonEmpty(cv["Status"], cv["State"]))
		}
	}
	if bbuStatus == "" {
		bbuStatus = stringify(status["BBU Status"])
	}
	if model.HasBBUPresent(bbuStatus) {
		ctrl.HasBBU = true
		ctrl.BBUHealthy = model.BBUHealthy(bbuStatus)
	}

	ctrl.Virtuals = parseMegaVDs(id, resp)
	ctrl.Physicals = parseMegaPDs(id, resp)
	// Some show-all payloads also embed per-drive Device attributes (SN, Model
	// Number). PD LIST stays the disk set; details only fill identity.
	applyMegaDriveDetails(ctrl, resp)
	return ctrl, nil
}

func parseMegaVDs(controllerID string, resp map[string]any) []model.VirtualDisk {
	var out []model.VirtualDisk
	for _, key := range []string{"VD LIST", "Virtual Drives", "VDs"} {
		list, ok := resp[key].([]any)
		if !ok {
			continue
		}
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			dg, vd := splitDGVD(stringify(firstNonEmpty(m["DG/VD"], m["DG/VD "], m["EID:Slt"])))
			if vd == "" {
				vd = stringify(firstNonEmpty(m["VD"], m["Virtual Drive"]))
			}
			if dg == "" {
				dg = stringify(firstNonEmpty(m["DG"], m["Disk Group"]))
			}
			if dg == "" {
				dg = "0"
			}
			state := stringify(firstNonEmpty(m["State"], m["Status"]))
			size := parseSizeBytes(stringify(firstNonEmpty(m["Size"], m["Capacity"])))
			level := normalizeRAIDLevel(stringify(firstNonEmpty(m["TYPE"], m["Type"], m["RAID Level"])))
			out = append(out, model.VirtualDisk{
				Controller: controllerID,
				DG:         dg,
				VD:         vd,
				RAIDLevel:  level,
				SizeBytes:  size,
				State:      model.MapVirtualDiskState(state),
			})
		}
	}
	return out
}

func parseMegaPDs(controllerID string, resp map[string]any) []model.PhysicalDisk {
	var out []model.PhysicalDisk
	for _, key := range []string{"PD LIST", "Physical Drives", "PDs"} {
		list, ok := resp[key].([]any)
		if !ok {
			continue
		}
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			enc, slot := splitEIDSlt(stringify(firstNonEmpty(m["EID:Slt"], m["EID:Slot"], m["Enclosure Device ID"])))
			if slot == "" {
				slot = stringify(firstNonEmpty(m["Slt"], m["Slot"], m["Slot Number"]))
			}
			if enc == "" {
				enc = stringify(firstNonEmpty(m["EID"], m["Enclosure"], m["DID"]))
			}
			rawState := stringify(firstNonEmpty(m["State"], m["Status"]))
			online, failed, missing, rebuild := model.MapPhysicalDiskState(rawState)
			sizeText := strings.TrimSpace(stringify(firstNonEmpty(m["Size"], m["Capacity"])))
			out = append(out, model.PhysicalDisk{
				Controller: controllerID,
				Enclosure:  enc,
				Slot:       slot,
				// PD LIST "Model" is the disk. Controller Basics "Model" is not read here.
				Model:     strings.TrimSpace(stringify(firstNonEmpty(m["Model"], m["Model Number"]))),
				Serial:    strings.TrimSpace(stringify(firstNonEmpty(m["SN"], m["Serial Number"], m["Serial"]))),
				Media:     stringify(firstNonEmpty(m["Med"], m["Media"], m["Type"])),
				RawState:  rawState,
				SizeText:  sizeText,
				SizeBytes: parseSizeBytes(sizeText),
				Online:    online,
				Failed:    failed,
				Missing:   missing,
				Rebuild:   rebuild,
			})
		}
	}
	return out
}

// applyMegaDriveDetails copies SN and a fuller Model Number from
// "Drive /cX/eY/sZ - Detailed Information" objects onto PD LIST rows.
// It does not add disks and does not replace SizeBytes: a PD LIST size of
// "0 KB" must stay 0 even when the detail block has a raw size.
func applyMegaDriveDetails(ctrl *model.Controller, resp map[string]any) {
	if ctrl == nil || resp == nil {
		return
	}
	for key, val := range resp {
		enc, slot, ok := parseDriveDetailKey(key)
		if !ok {
			continue
		}
		detail, ok := val.(map[string]any)
		if !ok {
			continue
		}
		attrs := nestedMapContaining(detail, "device attributes")
		if attrs == nil {
			continue
		}
		serial := strings.TrimSpace(stringify(firstNonEmpty(attrs["SN"], attrs["Serial Number"], attrs["Serial"])))
		modelNumber := strings.TrimSpace(stringify(firstNonEmpty(attrs["Model Number"], attrs["Model"])))
		for i := range ctrl.Physicals {
			pd := &ctrl.Physicals[i]
			if pd.Enclosure != enc || pd.Slot != slot {
				continue
			}
			if serial != "" {
				pd.Serial = serial
			}
			pd.Model = preferDiskModel(pd.Model, modelNumber)
			break
		}
	}
}

func parseDriveDetailKey(key string) (enc, slot string, ok bool) {
	m := reDriveDetail.FindStringSubmatch(strings.TrimSpace(key))
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

func nestedMapContaining(m map[string]any, needle string) map[string]any {
	needle = strings.ToLower(needle)
	for k, v := range m {
		if !strings.Contains(strings.ToLower(k), needle) {
			continue
		}
		child, ok := v.(map[string]any)
		if ok {
			return child
		}
	}
	return nil
}

// preferDiskModel keeps the PD LIST model and upgrades it only when the
// detailed Model Number is a longer form of the same string. Storcli's PD LIST
// column is sometimes truncated; a different model is not a guess.
func preferDiskModel(current, detailed string) string {
	current = strings.TrimSpace(current)
	detailed = strings.TrimSpace(detailed)
	if current == "" {
		return detailed
	}
	if detailed == "" {
		return current
	}
	if len(detailed) > len(current) && strings.HasPrefix(detailed, current) {
		return detailed
	}
	return current
}

func splitDGVD(s string) (dg, vd string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	parts := strings.Split(s, "/")
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "0", s
}

func splitEIDSlt(s string) (eid, slt string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	parts := strings.Split(s, ":")
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "0", s
}

func normalizeRAIDLevel(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	up := strings.ToUpper(s)
	if strings.HasPrefix(up, "RAID") {
		return strings.ReplaceAll(up, " ", "")
	}
	// storcli often uses "RAID1", "RAID0"...
	return up
}

func parseSizeBytes(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	val, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	unit := "B"
	if len(fields) > 1 {
		unit = strings.ToUpper(fields[1])
	}
	switch unit {
	case "KB", "KIB":
		return val * 1024
	case "MB", "MIB":
		return val * 1024 * 1024
	case "GB", "GIB":
		return val * 1024 * 1024 * 1024
	case "TB", "TIB":
		return val * 1024 * 1024 * 1024 * 1024
	default:
		return val
	}
}

func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func firstNonEmpty(vals ...any) any {
	for _, v := range vals {
		if stringify(v) != "" {
			return v
		}
	}
	return ""
}
