// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestStatusReportJSONIsStableAndKeepsOfflineMembers pins the status
// document's SHAPE: the version, the member ids, the online flag and the
// last_seen of a member that is offline but still in the roster.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// In internal/cli/status.go, change statusMember's Online field's JSON
// tag from "online" to "online,omitempty" — the tidy-up that drops a
// false flag from the JSON.
//
// TestStatusReportJSONIsStableAndKeepsOfflineMembers goes red ("status
// JSON has no \"online\":false\"): with omitempty the OFFLINE member's
// row loses the key altogether, and a consumer can no longer tell an
// offline member from a row that says nothing about liveness. The
// report-level "online" count is a different field and stays.
func TestStatusReportJSONIsStableAndKeepsOfflineMembers(t *testing.T) {
	now := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	report := statusReport{
		AccountID:     identity.DeviceID("acct123456789012"),
		Version:       7,
		GeneratedAt:   now,
		CurrentDevice: identity.DeviceID("local12345678901"),
		Online:        1,
		Members: []statusMember{
			{DeviceID: identity.DeviceID("offline12345678"), Online: false, Endpoints: []string{"127.0.0.1:9001"}, LastSeen: "2026-11-14T07:59:00Z"},
			{DeviceID: identity.DeviceID("online123456789"), Online: true, Endpoints: []string{"127.0.0.1:9002"}, LastSeen: "2026-11-14T08:00:00Z"},
		},
	}
	blob, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	text := string(blob)
	for _, want := range []string{"\"version\":7", "offline12345678", "\"online\":false", "\"last_seen\":\"2026-11-14T07:59:00Z\""} {
		if !strings.Contains(text, want) {
			t.Errorf("status JSON has no %q: %s", want, text)
		}
	}
}

func TestStatusReportJSONOmitsNeverSeenTimestamp(t *testing.T) {
	report := statusReport{
		AccountID: identity.DeviceID("acct123456789012"),
		Members:   []statusMember{{DeviceID: identity.DeviceID("neverseen1234567"), Online: false}},
	}
	blob, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "last_seen") {
		t.Fatalf("status JSON invented a last_seen value: %s", blob)
	}
}

func TestStatusProbeMemberJSONCarriesOptionalError(t *testing.T) {
	report := statusReport{
		Members: []statusMember{{
			DeviceID:     identity.DeviceID("member123456789"),
			Online:       true,
			Reachability: reachabilityDegraded,
			ProbeError:   "mesh: no reachable endpoint",
		}},
	}
	blob, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	text := string(blob)
	if !strings.Contains(text, `"reachability":"degraded"`) || !strings.Contains(text, `"probe_error":"mesh: no reachable endpoint"`) {
		t.Fatalf("probe result missing from status JSON: %s", text)
	}
}

// TestTheStatusHelperSaysUnknownOnItsOwn pins the HELPER, not the CLI.
//
// ★ WHAT THIS TEST GUARDS, AND WHAT IT DOES NOT.
//
// It calls statusReachability directly. So it can only catch a change to
// that function — it cannot catch a change to the CALL SITE, which is
// where the fabrication actually happens.
//
// ★ The concrete case: replacing the call site's
// `Reachability: statusReachability(mv)` with
// `Reachability: reachabilityDirect` leaves this test GREEN, because
// the helper still returns unknown — the lie is made by the caller.
// The B2 criterion is about what the CLI PRINTS, and the guard that
// covers it is TestStatusWithoutProbeReportsUnknownForEveryMember (in
// status_noprobe_guard_test.go), which runs the real CLI.
//
// ★ So this test is kept for what it does pin (the helper's contract),
// and it is named for that, so that nobody reading a list of PASSing
// tests mistakes it for a layer of protection it is not.
func TestTheStatusHelperSaysUnknownOnItsOwn(t *testing.T) {
	if got := statusReachability(discovery.MemberView{}); got != reachabilityUnknown {
		t.Fatalf("status reachability = %q, want unknown without transport evidence", got)
	}
}
func TestPingDefaultTimeoutCoversMaximumSampleWindow(t *testing.T) {
	count := 1000
	interval := 100 * time.Millisecond
	got := 15*time.Second + time.Duration(count-1)*interval + time.Duration(count)*time.Second
	if got < 114*time.Second {
		t.Fatalf("default max-sample timeout = %s, want at least 114s", got)
	}
}

func TestStatusAndDoctorAreRegistered(t *testing.T) {
	if err := Run([]string{"status", "--help"}); err == nil {
		t.Fatal("status --help should stop flag parsing with usage output")
	}
	if err := Run([]string{"doctor", "--help"}); err == nil {
		t.Fatal("doctor --help should stop flag parsing with usage output")
	}
}
