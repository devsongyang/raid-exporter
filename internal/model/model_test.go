package model

import "testing"

func TestMapVirtualDiskState(t *testing.T) {
	cases := []struct {
		in   string
		want VDState
	}{
		{"Optl", VDOptimal},
		{"Optimal", VDOptimal},
		{"Okay", VDOptimal},
		{"Dgrd", VDDegraded},
		{"Pdgd", VDDegraded},
		{"Degraded", VDDegraded},
		{"Partially Degraded", VDDegraded},
		{"Rebuilding", VDDegraded},
		{"OfLn", VDOffline},
		{"Offln", VDOffline},
		{"Offline", VDOffline},
		{"Failed", VDOffline},
		{"SomethingNew", VDUnknown},
	}
	for _, tc := range cases {
		if got := MapVirtualDiskState(tc.in); got != tc.want {
			t.Fatalf("%q: got %v want %v", tc.in, got, tc.want)
		}
	}
}

func TestMapPhysicalDiskState(t *testing.T) {
	cases := []struct {
		in                               string
		online, failed, missing, rebuild bool
	}{
		{"Onln", true, false, false, false},
		{"Online", true, false, false, false},
		{"Ready", true, false, false, false},
		{"JBOD", true, false, false, false},
		{"UGood", true, false, false, false},
		{"UG", true, false, false, false},
		{"Unconfigured Good", true, false, false, false},
		{"GHS", true, false, false, false},
		{"DHS", true, false, false, false},
		{"Hotspare", true, false, false, false},
		{"Rbld", true, false, false, true},
		{"Rebuild", true, false, false, true},
		{"Failed", false, true, false, false},
		{"UBad", false, true, false, false},
		{"Offln", false, true, false, false},
		{"Miss", false, false, true, false},
		{"Msng", false, false, true, false},
		{"Missing", false, false, true, false},
		{"Failed - Missing", false, false, true, false},
		// perccli legend: UBUnsp = UBad Unsupported. The short code does not
		// contain "ubad", so it must be matched on its own.
		{"UBUnsp", false, true, false, false},
		{"UBad Unsupported", false, true, false, false},
		{"Unconfigured Bad Unsupported", false, true, false, false},
		{"UGUnsp", false, true, false, false},
		{"UGood Unsupported", false, true, false, false},
		{"Unconfigured Good Unsupported", false, true, false, false},
		{"Unsupported", false, true, false, false},
		{"Unusable", false, true, false, false},
		{"Frgn", false, true, false, false},
		{"Foreign", false, true, false, false},
		{"UGShld", false, true, false, false},
		{"UGood shielded", false, true, false, false},
		{"CFShld", false, true, false, false},
		{"Configured shielded", false, true, false, false},
		{"HSPShld", false, true, false, false},
		{"Hotspare shielded", false, true, false, false},
		{"CBShld", false, true, false, false},
		{"Copyback Shielded", false, true, false, false},
		// Healthy states, including a foreign DG flag glued onto UGood, stay online.
		{"UGood F", true, false, false, false},
		{"UGood Foreign", true, false, false, false},
		{"F", false, false, false, false},
		// Transitional perccli states are not failures.
		{"Cpybck", false, false, false, false},
		{"CopyBack", false, false, false, false},
		{"Sntze", false, false, false, false},
		{"Sanitize", false, false, false, false},
		{"WeirdState", false, false, false, false},
		{"Unkwn", false, false, false, false},
	}
	for _, tc := range cases {
		o, f, m, r := MapPhysicalDiskState(tc.in)
		if o != tc.online || f != tc.failed || m != tc.missing || r != tc.rebuild {
			t.Fatalf("%q: got online=%v failed=%v missing=%v rebuild=%v", tc.in, o, f, m, r)
		}
	}
}

func TestControllerAndBBU(t *testing.T) {
	if !ControllerHealthy("Optimal") {
		t.Fatal("expected Optimal healthy")
	}
	if ControllerHealthy("Degraded") {
		t.Fatal("expected Degraded unhealthy")
	}
	if HasBBUPresent("N/A") || HasBBUPresent("-") || HasBBUPresent("None") || HasBBUPresent("Absent") {
		t.Fatal("N/A, None, and Absent must not count as present BBU")
	}
	for _, absent := range []string{"No Battery Connected", "Not Applicable", "Not Available", "Not Present"} {
		if HasBBUPresent(absent) {
			t.Fatalf("%q must not count as present BBU", absent)
		}
	}
	if !HasBBUPresent("Optimal") || !HasBBUPresent("Not Optimal") {
		t.Fatal("Optimal and Not Optimal should count as a present BBU")
	}
	if !BBUHealthy("Optimal") {
		t.Fatal("expected BBU healthy")
	}
}
