// Package model defines the vendor-neutral RAID snapshot used by all backends.
package model

import (
	"strings"
)

// Snapshot is the normalized result of one scrape.
type Snapshot struct {
	Tool        string
	Controllers []Controller
}

// Controller describes one RAID controller.
type Controller struct {
	ID       string
	Vendor   string
	Model    string
	Firmware string
	Package  string
	Healthy  bool
	// HasBBU is true only when a BBU/Cachevault is present.
	// N/A, None, Absent, and "No Battery Connected" do not count.
	HasBBU     bool
	BBUHealthy bool
	Virtuals   []VirtualDisk
	Physicals  []PhysicalDisk
}

// VirtualDisk is a VD / logical drive.
type VirtualDisk struct {
	Controller string
	DG         string
	VD         string
	RAIDLevel  string
	SizeBytes  float64
	State      VDState
}

// PhysicalDisk is a PD identified by enclosure+slot.
type PhysicalDisk struct {
	Controller string
	Enclosure  string
	Slot       string
	// Model and Serial are disk identity from the vendor CLI. They are empty
	// when the CLI omits them, and they are never copied from the controller.
	Model    string
	Serial   string
	Media    string
	RawState string
	// SizeText is the vendor size string ("558.375 GB", "0 KB", "915715 MB").
	// SizeBytes is parsed from that string. A reported 0 stays 0.
	SizeText  string
	SizeBytes float64
	Online    bool
	Failed    bool
	Missing   bool
	Rebuild   bool
}

// VDState is a mutually exclusive virtual-disk health class.
type VDState int

const (
	VDUnknown VDState = iota
	VDOptimal
	VDDegraded
	VDOffline
)

func (s VDState) Optimal() float64 {
	if s == VDOptimal {
		return 1
	}
	return 0
}

func (s VDState) Degraded() float64 {
	if s == VDDegraded {
		return 1
	}
	return 0
}

func (s VDState) Offline() float64 {
	if s == VDOffline {
		return 1
	}
	return 0
}

// MapVirtualDiskState maps vendor VD state strings to a normalized state.
// Unknown values must not become Optimal.
func MapVirtualDiskState(raw string) VDState {
	s := normalize(raw)
	switch s {
	case "optl", "optimal", "okay", "ok":
		return VDOptimal
	case "dgrd", "pdgd", "degraded", "partiallydegraded", "rebuilding":
		return VDDegraded
	case "ofln", "offln", "offline", "failed":
		return VDOffline
	default:
		if strings.Contains(s, "degrad") || strings.Contains(s, "rebuild") || strings.Contains(s, "pdgd") || strings.Contains(s, "dgrd") {
			return VDDegraded
		}
		if strings.Contains(s, "offl") || strings.Contains(s, "fail") {
			return VDOffline
		}
		return VDUnknown
	}
}

// MapPhysicalDiskState maps vendor PD state strings onto online/failed/missing/rebuild flags.
//
// JBOD, UGood, and hot spares are healthy online disks. A perccli foreign DG flag
// ("F") on an otherwise UGood drive is not part of the state string and stays online.
//
// perccli states that are bad, unsupported, foreign, or unusable count as failed:
// UBUnsp (UBad Unsupported), UGUnsp (UGood Unsupported), Frgn/Foreign, and the
// shielded states UGShld, CFShld, HSPShld, and CBShld, plus their long forms.
// Those drives are present but not usable members. Msng (perccli's abbreviation
// for Missing) counts as missing. Copyback (Cpybck) and sanitize (Sntze) are
// transitional and are not failed. Unknown values are not guessed as failed.
func MapPhysicalDiskState(raw string) (online, failed, missing, rebuild bool) {
	s := normalize(raw)
	switch {
	case physicalDiskMissing(s):
		return false, false, true, false
	case physicalDiskRebuild(s):
		return true, false, false, true
	case physicalDiskFailed(s):
		return false, true, false, false
	case physicalDiskOnline(s):
		return true, false, false, false
	default:
		// Unknown: do not guess failed.
		return false, false, false, false
	}
}

func physicalDiskMissing(s string) bool {
	return s == "miss" || s == "msng" || s == "missing" ||
		strings.Contains(s, "missing") || strings.Contains(s, "msng")
}

func physicalDiskRebuild(s string) bool {
	return s == "rbld" || strings.Contains(s, "rebuild")
}

// physicalDiskFailed reports states perccli/storcli use for a drive that is
// present but bad or not usable. Unsupported and shielded checks run before any
// "ugood"/"hotspare" online match so "UGood Unsupported" and "Hotspare shielded"
// are not counted as healthy.
func physicalDiskFailed(s string) bool {
	switch s {
	case "ubad", "unconfiguredbad", "failed",
		"ofln", "offln", "offline",
		"ubunsp", "ugunsp", "unsupported", "unusable",
		"frgn", "foreign",
		"ugshld", "cfshld", "hspshld", "cbshld":
		return true
	}
	if strings.Contains(s, "unsupported") || strings.Contains(s, "unusable") ||
		strings.Contains(s, "ubunsp") || strings.Contains(s, "ugunsp") ||
		strings.Contains(s, "shield") || strings.Contains(s, "shld") ||
		strings.Contains(s, "unconfiguredbad") || strings.Contains(s, "ubad") ||
		strings.Contains(s, "fail") || strings.Contains(s, "offline") ||
		strings.Contains(s, "offln") || strings.Contains(s, "ofln") {
		return true
	}
	// Foreign only when the state itself says so. A healthy disk that also
	// mentions foreign ("UGood Foreign") stays online. The single-letter DG
	// flag in "UGood F" never contains "foreign"/"frgn"; the "ugood"
	// substring classifies it as online below.
	if strings.Contains(s, "foreign") || strings.Contains(s, "frgn") {
		return !strings.Contains(s, "ugood") && !strings.Contains(s, "jbod") &&
			!strings.Contains(s, "hotspare") && !strings.Contains(s, "onln") &&
			!strings.Contains(s, "online")
	}
	return false
}

func physicalDiskOnline(s string) bool {
	switch s {
	case "onln", "online", "ready",
		"jbod", "ugood", "ug", "unconfiguredgood", "readyjbod",
		"ghs", "dhs", "hotspare",
		"globalhotspare", "dedicatedhotspare":
		return true
	default:
		return strings.Contains(s, "hotspare") || strings.Contains(s, "jbod") || strings.Contains(s, "ugood")
	}
}

// ControllerHealthy reports whether a controller status string is healthy.
func ControllerHealthy(raw string) bool {
	s := normalize(raw)
	return s == "optimal" || s == "ok" || s == "okay" || s == "optl" || strings.HasPrefix(s, "optimal")
}

// BBUHealthy maps BBU/Cachevault status; caller must only invoke when present.
func BBUHealthy(raw string) bool {
	s := normalize(raw)
	if s == "" || s == "na" || s == "n/a" || s == "absent" || s == "missing" {
		return false
	}
	return s == "optimal" || s == "ok" || s == "okay" || s == "ready" ||
		s == "good" || strings.HasPrefix(s, "optimal")
}

// HasBBUPresent returns false for N/A, None, Absent, No Battery Connected,
// Not Applicable, and similar "no pack installed" markers.
func HasBBUPresent(raw string) bool {
	s := normalize(raw)
	switch s {
	case "", "na", "n/a", "absent", "none", "missing", "-",
		"notapplicable", "notavailable", "notpresent", "notinstalled",
		"notconnected", "nobattery", "nobatteryconnected", "nobatterypresent":
		return false
	}
	// Arcconf UCLI reports a missing pack as "No Battery Connected".
	// Keep "Not Optimal" and other real statuses present.
	if strings.Contains(s, "nobattery") || strings.Contains(s, "notapplicable") ||
		strings.Contains(s, "notavailable") || strings.Contains(s, "notpresent") ||
		strings.Contains(s, "notinstalled") || strings.Contains(s, "notconnected") {
		return false
	}
	return true
}

func normalize(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, "(", "")
	s = strings.ReplaceAll(s, ")", "")
	return s
}
