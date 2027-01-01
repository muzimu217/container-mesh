// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// M5-32: `cmesh check`, the join-state pre-flight.
//
// WHAT IS PINNED WHERE. The command's verdicts are tested on two levels:
//
//   - the small, pure decisions (exit-code ordering, the saved renewal
//     record's face) are driven directly, so a broken rule is red without
//     any fixture;
//   - the command's wiring is driven through Run against the SAME loopback
//     anchors the renewal guards use (newRenewAnchor / newCLIRelayFixture):
//     a real anchor, a real join, and then check reading the files that
//     join wrote. No test dials a foreign host; every anchor lives on the
//     loopback the transport hook routes to.
//
// WALL-CLOCK RULE. The latency numbers check displays are never asserted:
// the tests assert statuses, key presence and the next-step text, never a
// measured duration.

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// ---------------------------------------------------------------------------
// THE PURE DECISIONS.
// ---------------------------------------------------------------------------

// TestCheckExitCodeOrdering pins the verdict: 2 any fail, else 1 any warn,
// else 0 — and a skipped section weighs nothing.
func TestCheckExitCodeOrdering(t *testing.T) {
	sec := func(status string) *checkCredentialSection {
		return &checkCredentialSection{Status: status}
	}
	tests := []struct {
		name   string
		state  string
		cred   *checkCredentialSection
		anchor *checkAnchorSection
		trunk  *checkTrunkSection
		want   int
	}{
		{"all green", checkStatusOK, sec(checkStatusOK), &checkAnchorSection{Status: checkStatusOK}, &checkTrunkSection{Status: checkStatusOK}, 0},
		{"a warn is a 1", checkStatusOK, sec(checkStatusWarn), &checkAnchorSection{Status: checkStatusOK}, nil, 1},
		{"a fail is a 2", checkStatusOK, sec(checkStatusOK), &checkAnchorSection{Status: checkStatusFail}, nil, 2},
		{"fail beats warn", checkStatusWarn, sec(checkStatusFail), nil, nil, 2},
		{"skipped weighs nothing", checkStatusOK, nil, nil, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := &checkReport{
				State:      checkStateSection{Status: tt.state},
				Credential: tt.cred,
				Anchor:     tt.anchor,
				Trunk:      tt.trunk,
			}
			if got := checkExitCode(rep); got != tt.want {
				t.Fatalf("checkExitCode = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestCheckRenewalFaceMatchesTheProductTruthTable pins the saved-record
// faces against the SAME truth table joinedByCredentialRecord implements
// (TestSavedJoinRecordSaysWhetherTheDeviceEnrolledWithACredential): a named
// network is a credential record by construction; the default network's
// marker and pre-scrub credential say renewal runs; an invite says no
// credential ever existed; and an EMPTY record on the default network is
// the D-1 defect face — warn, with the rejoin command in the hint.
func TestCheckRenewalFaceMatchesTheProductTruthTable(t *testing.T) {
	tests := []struct {
		name       string
		network    string
		saved      string
		wantKind   string
		wantStatus string
	}{
		{"a named network is a credential record by construction", "beta", "", "credential", checkStatusOK},
		{"the default network carries the credential marker", "default", "credential", "credential", checkStatusOK},
		{"a pre-scrub credential string still says credential", "default", "cmesh1.not-a-real-public-half.not-a-real-secret-half", "credential", checkStatusOK},
		{"an unnamed network with the marker", "", "credential", "credential", checkStatusOK},
		{"the default network joined through an invite", "default", "cmesh://join?account=abc&disc=mesh.example%3A4500", "invite", checkStatusOK},
		{"the default network with an erased record warns", "default", "", "none", checkStatusWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, status, hint := checkRenewalFace(tt.network, tt.saved)
			if kind != tt.wantKind || status != tt.wantStatus {
				t.Fatalf("checkRenewalFace(%q, %q) = (%q, %q), want (%q, %q)",
					tt.network, tt.saved, kind, status, tt.wantKind, tt.wantStatus)
			}
			if status == checkStatusWarn && !strings.Contains(hint, rejoinCommand) {
				t.Fatalf("the erased-record warn does not hand over the rejoin command:\n%s", hint)
			}
			if status == checkStatusOK && hint != "" {
				t.Fatalf("a green renewal face carries no hint, got:\n%s", hint)
			}
		})
	}
}

// TestCheckTimeoutBudgetGuards pins the usage guards: a non-positive budget
// and a budget at or above the transport's handshake ceiling are refused —
// the ceiling is where the TRANSPORT would report first, and its timeout
// reads like an unreachable peer instead of a slow one. A budget under the
// ceiling is accepted: the command RUNS (its Err is nil — the state section
// on an empty directory is a verdict, not a usage error) and exits 2.
func TestCheckTimeoutBudgetGuards(t *testing.T) {
	for _, budget := range []string{"0s", "-1s", "15s", "60s"} {
		err := Run([]string{"check", "--state", t.TempDir(), "--timeout", budget})
		var exit ExitError
		if !errors.As(err, &exit) || exit.Code != 2 || exit.Err == nil ||
			!strings.Contains(exit.Err.Error(), "check --timeout") {
			t.Fatalf("--timeout %s: got %v, want a usage error naming the flag (exit 2)", budget, err)
		}
	}
	var code int
	captureStdout(t, func() {
		e := Run([]string{"check", "--state", t.TempDir(), "--timeout", "14s"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check --timeout 14s did not return an ExitError: %v", e)
		}
		code = exit.Code
		if exit.Err != nil {
			t.Fatalf("--timeout 14s (under the ceiling) was refused: %v", e)
		}
	})
	if code != 2 {
		t.Fatalf("--timeout 14s: the command ran and must exit 2 on the empty state dir, got %d", code)
	}
}

// ---------------------------------------------------------------------------
// THE COMMAND, AGAINST LOOPBACK ANCHORS.
// ---------------------------------------------------------------------------

// checkEditSavedConfig rewrites one saved join configuration in place —
// the way an older build's write-back or a hand-set trunk left it.
func checkEditSavedConfig(t *testing.T, dir string, edit func(m map[string]any)) {
	t.Helper()
	path := filepath.Join(dir, "discovery.json")
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the state directory holds no saved join configuration: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(blob, &m); err != nil {
		t.Fatalf("the saved join configuration does not parse: %v", err)
	}
	edit(m)
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// checkTrunkPort reads the port the anchor actually serves from the saved
// configuration's discovery address (mesh.example:<port>): the anchor
// serves HTTP, the members stream and the relay trunk on ONE port.
func checkTrunkPort(t *testing.T, dir string) string {
	t.Helper()
	blob, err := os.ReadFile(filepath.Join(dir, "discovery.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(blob, &m); err != nil {
		t.Fatal(err)
	}
	addrs, ok := m["discovery_addrs"].([]any)
	if !ok || len(addrs) == 0 {
		t.Fatal("the saved join configuration names no discovery address")
	}
	_, port, err := net.SplitHostPort(addrs[0].(string))
	if err != nil {
		t.Fatalf("the saved discovery address is not host:port: %v", err)
	}
	return port
}

// TestCheckJSONKeysOnAHealthyMember runs check against the files a REAL
// join wrote (the fixture joins a pure-outbound member over the loopback
// transport hook) and pins the JSON contract: fixed keys collected,
// uncollected keys ABSENT (no trunk configured, no --cred-file), and the
// trunk's skip reason recorded — a member without a trunk is a shape, not
// a silence.
func TestCheckJSONKeysOnAHealthyMember(t *testing.T) {
	f := newCLIRelayFixture(t)

	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", f.joinerDir, "--device-passphrase", f.pass, "--json"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 0 {
		t.Fatalf("a healthy member must exit 0, got %d:\n%s", code, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}

	// The state section: green, with the device ID the join created.
	state, ok := doc["state"].(map[string]any)
	if !ok {
		t.Fatalf("the report has no state section:\n%s", raw)
	}
	if state["status"] != checkStatusOK {
		t.Fatalf("the state section is %v, want ok:\n%s", state["status"], raw)
	}
	if state["device_id"] != string(f.joinerDev) {
		t.Fatalf("the state section names device %v, want %s", state["device_id"], f.joinerDev)
	}
	if state["role"] != "member" {
		t.Fatalf("a member's state section says role %v, want member", state["role"])
	}
	// A member with no local certificate file has no cert facts: absence,
	// never a fabricated value.
	if _, present := state["cert_file"]; present {
		t.Fatalf("the state section invented a cert_file key:\n%s", raw)
	}

	// The credential section: the invite record is named for what it is.
	cred, ok := doc["credential"].(map[string]any)
	if !ok {
		t.Fatalf("the report has no credential section:\n%s", raw)
	}
	if cred["status"] != checkStatusOK {
		t.Fatalf("the credential section is %v, want ok:\n%s", cred["status"], raw)
	}
	if cred["renewal_record"] != "invite" {
		t.Fatalf("an invite join's renewal record is %v, want invite", cred["renewal_record"])
	}
	if _, present := cred["cred_file"]; present {
		t.Fatalf("no --cred-file was given, yet the section carries cred_file:\n%s", raw)
	}

	// The anchor section: green, against the anchors the configuration
	// names.
	anchor, ok := doc["anchor"].(map[string]any)
	if !ok {
		t.Fatalf("the report has no anchor section:\n%s", raw)
	}
	if anchor["status"] != checkStatusOK {
		t.Fatalf("the anchor section is %v, want ok:\n%s", anchor["status"], raw)
	}
	if addrs, ok := anchor["addrs"].([]any); !ok || len(addrs) == 0 {
		t.Fatalf("the anchor section names no probed address:\n%s", raw)
	}

	// No trunk was configured: NO trunk key, and the skip list says why.
	if _, present := doc["trunk"]; present {
		t.Fatalf("a member without a trunk must not carry a trunk key:\n%s", raw)
	}
	skips, ok := doc["skips"].([]any)
	if !ok {
		t.Fatalf("the report has no skips list:\n%s", raw)
	}
	foundTrunkSkip := false
	for _, s := range skips {
		m := s.(map[string]any)
		if m["section"] == "trunk" && strings.Contains(m["reason"].(string), "no trunk configured") {
			foundTrunkSkip = true
		}
	}
	if !foundTrunkSkip {
		t.Fatalf("the trunk's absence carries no skip reason:\n%s", raw)
	}
}

// TestCheckHumanScreenShowsEverySectionAndTheVerdict pins the one-screen
// contract: every section gets a line — present or skipped — and the
// verdict names the exit code.
func TestCheckHumanScreenShowsEverySectionAndTheVerdict(t *testing.T) {
	f := newCLIRelayFixture(t)

	var code int
	out := captureStdout(t, func() {
		e := Run([]string{"check", "--state", f.joinerDir, "--device-passphrase", f.pass})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 0 {
		t.Fatalf("a healthy member must exit 0, got %d", code)
	}
	for _, want := range []string{
		"network default",
		string(f.joinerDev),
		"identity parses",
		"saved renewal record: invite",
		"anchor",
		"verified view in ",
		"skipped: no trunk configured",
		"verdict: ok (exit 0)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the one-screen report is missing %q:\n%s", want, out)
		}
	}
}

// TestCheckWarnsOnTheErasedRenewalRecord is the D-1 defect face, on the
// files a real credential join wrote: the saved configuration's record is
// erased the way an older build's first restart erased it, and check must
// WARN — not fail — while the anchor itself answers fine. Exit 1.
func TestCheckWarnsOnTheErasedRenewalRecord(t *testing.T) {
	anchor := newRenewAnchor(t, nil, nil, 5)
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = renewRouteTransport(t, map[string]string{"mesh.example": anchor.target})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	joins := useRenewJoins(t)

	root := t.TempDir()
	dev, err := ensureDeviceIdentity(root, renewPass)
	if err != nil {
		t.Fatal(err)
	}
	first := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass, "--cred", anchor.credStr})
	renewWaitFor(t, "the credential join to enrol the device", 30*time.Second, first,
		func() bool { return anchor.members.Contains(dev.ID()) })
	joins.stop(t)

	// The erase: the exact defect an older build's first restart left on
	// disk (the record of HOW this device joined, gone).
	checkEditSavedConfig(t, root, func(m map[string]any) { m["invite"] = "" })

	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", root, "--device-passphrase", renewPass, "--json"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 1 {
		t.Fatalf("an erased renewal record beside a healthy anchor must exit 1, got %d:\n%s", code, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}
	cred, ok := doc["credential"].(map[string]any)
	if !ok {
		t.Fatalf("the report has no credential section:\n%s", raw)
	}
	if cred["status"] != checkStatusWarn {
		t.Fatalf("the credential section is %v, want warn:\n%s", cred["status"], raw)
	}
	if cred["renewal_record"] != "none" {
		t.Fatalf("the erased record is %v, want none", cred["renewal_record"])
	}
	if !strings.Contains(cred["hint"].(string), rejoinCommand) {
		t.Fatalf("the warn does not hand over the rejoin command:\n%s", raw)
	}
	anchorSec, ok := doc["anchor"].(map[string]any)
	if !ok || anchorSec["status"] != checkStatusOK {
		t.Fatalf("the anchor itself answers fine, so its section must be ok:\n%s", raw)
	}
	// And the credential string the join used must not leak into the report.
	renewAssertNoCredential(t, raw, anchor.credStr)
}

// TestCheckAnchorUnreachableFailsWithNextStep: a saved configuration that
// names an anchor nothing is listening on. The state is healthy, the
// record is fine, and the anchor section must FAIL with the next step —
// the exit code is 2, and the failure names the snapshot wait it gave up
// on (this command's budget, not the transport's).
func TestCheckAnchorUnreachableFailsWithNextStep(t *testing.T) {
	// The address is loopback on purpose (a dead port, refused at once);
	// the private-deployment switch is the operator's own way of allowing
	// that, exactly as the join's own tests do.
	t.Setenv("CMESH_ALLOW_PRIVATE_DISCOVERY", "1")

	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := ensureDeviceIdentity(dir, "check-pass"); err != nil {
		t.Fatal(err)
	}
	cfg := discoveryConfig{
		Invite:         "credential",
		AccountID:      string(acc.ID()),
		AccountPub:     acc.PublicKey(),
		DiscoveryAddrs: []string{"127.0.0.1:1"},
		SavedAt:        time.Now().UTC(),
	}
	blob, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "discovery.json"), blob, 0o600); err != nil {
		t.Fatal(err)
	}

	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", dir, "--device-passphrase", "check-pass",
			"--json", "--timeout", "1s"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 2 {
		t.Fatalf("an unreachable anchor must exit 2, got %d:\n%s", code, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}
	anchorSec, ok := doc["anchor"].(map[string]any)
	if !ok {
		t.Fatalf("the report has no anchor section:\n%s", raw)
	}
	if anchorSec["status"] != checkStatusFail {
		t.Fatalf("the anchor section is %v, want fail:\n%s", anchorSec["status"], raw)
	}
	if !strings.Contains(anchorSec["hint"].(string), "cmesh doctor") {
		t.Fatalf("the anchor failure carries no next step:\n%s", raw)
	}
	if !strings.Contains(anchorSec["error"].(string), "no member view within") {
		t.Fatalf("the failure does not name the snapshot wait it gave up on:\n%s", raw)
	}
	// The trunk was never configured here: absent key, recorded reason.
	if _, present := doc["trunk"]; present {
		t.Fatalf("a configuration without a trunk must not carry a trunk key:\n%s", raw)
	}
}

// TestCheckTrunkDialOnLoopbackAnchor: a member whose saved configuration
// carries a trunk (the shape a --network-trunk join writes). The trunk is
// the anchor itself — HTTP, members stream and relay ALPN on ONE port —
// and check must dial it on the relay ALPN the way the real join does,
// against the session's own verified view. Exit 0, with the endpoint and
// the trunk device ID named.
func TestCheckTrunkDialOnLoopbackAnchor(t *testing.T) {
	f := newCLIRelayFixture(t)
	port := checkTrunkPort(t, f.joinerDir)
	checkEditSavedConfig(t, f.joinerDir, func(m map[string]any) {
		m["trunk_endpoint"] = net.JoinHostPort("127.0.0.1", port)
		m["trunk_id"] = string(f.ownerDev)
	})

	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", f.joinerDir, "--device-passphrase", f.pass, "--json"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 0 {
		t.Fatalf("a reachable trunk beside a reachable anchor must exit 0, got %d:\n%s", code, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}
	trunk, ok := doc["trunk"].(map[string]any)
	if !ok {
		t.Fatalf("a configured trunk must carry a trunk section:\n%s", raw)
	}
	if trunk["status"] != checkStatusOK {
		t.Fatalf("the trunk section is %v, want ok:\n%s", trunk["status"], raw)
	}
	if trunk["trunk_id"] != string(f.ownerDev) {
		t.Fatalf("the trunk section names trunk %v, want %s", trunk["trunk_id"], f.ownerDev)
	}
	if trunk["endpoint"] != net.JoinHostPort("127.0.0.1", port) {
		t.Fatalf("the trunk section names endpoint %v, want the anchor's announced port %s", trunk["endpoint"], port)
	}
}

// TestCheckTrunkFailureNamesTheNextStep: a configured trunk whose endpoint
// is a black hole. The probe's budget (500 ms here) is what fires first —
// the transport's handshake ceiling and dial budget are far longer — so
// the failure is the probe's own, and it carries the rejoin command that
// rewrites the saved trunk. The anchor itself is fine in this shape.
func TestCheckTrunkFailureNamesTheNextStep(t *testing.T) {
	f := newCLIRelayFixture(t)
	checkEditSavedConfig(t, f.joinerDir, func(m map[string]any) {
		m["trunk_endpoint"] = "127.0.0.1:1"
		m["trunk_id"] = string(f.ownerDev)
	})

	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", f.joinerDir, "--device-passphrase", f.pass,
			"--json", "--timeout", "500ms"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 2 {
		t.Fatalf("a dead trunk must exit 2, got %d:\n%s", code, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}
	trunk, ok := doc["trunk"].(map[string]any)
	if !ok {
		t.Fatalf("a configured trunk must carry a trunk section:\n%s", raw)
	}
	if trunk["status"] != checkStatusFail {
		t.Fatalf("the trunk section is %v, want fail:\n%s", trunk["status"], raw)
	}
	if !strings.Contains(trunk["hint"].(string), "--network-trunk") {
		t.Fatalf("the trunk failure carries no next step:\n%s", raw)
	}
	anchorSec := doc["anchor"].(map[string]any)
	if anchorSec["status"] != checkStatusOK {
		t.Fatalf("the anchor section is %v, want ok — the failure is the trunk's:\n%s", anchorSec["status"], raw)
	}
}

// TestCheckOnAnAnchorStateSkipsTheJoinSections: the anchor is the network,
// not a member of it. Its state directory is healthy, every join-shaped
// section is skipped WITH the reason, and the verdict stays green — the
// anchor is never told to join (Round 104).
func TestCheckOnAnAnchorStateSkipsTheJoinSections(t *testing.T) {
	f := newCLIRelayFixture(t)

	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", f.ownerDir, "--device-passphrase", f.pass, "--json"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	if code != 0 {
		t.Fatalf("an anchor's state directory is healthy, exit 0, got %d:\n%s", code, raw)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}
	state := doc["state"].(map[string]any)
	if state["status"] != checkStatusOK || state["role"] != "anchor" {
		t.Fatalf("the state section is %v/%v, want ok/anchor:\n%s", state["status"], state["role"], raw)
	}
	for _, section := range []string{"credential", "anchor", "trunk"} {
		if _, present := doc[section]; present {
			t.Fatalf("an anchor must not carry a %s section:\n%s", section, raw)
		}
	}
	skips, ok := doc["skips"].([]any)
	if !ok || len(skips) < 3 {
		t.Fatalf("the anchor's skipped sections carry no reasons:\n%s", raw)
	}
	reasons := map[string]bool{}
	for _, s := range skips {
		m := s.(map[string]any)
		reasons[m["section"].(string)] = true
		if !strings.Contains(m["reason"].(string), "ANCHOR") {
			t.Fatalf("the skip reason for %v does not say the node is the anchor:\n%s", m["section"], raw)
		}
	}
	for _, section := range []string{"credential", "anchor", "trunk"} {
		if !reasons[section] {
			t.Fatalf("the %s section's skip is not recorded:\n%s", section, raw)
		}
	}
}

// TestCheckCredFileFactsAreIndependentOfTheState: the --cred-file facts
// run even when the state directory is missing — a broken identity and a
// broken credential are independent facts, and hiding one behind the
// other would cost the operator a round trip. Fresh, short-lived and
// expired credentials land in ok / warn / fail respectively, and the
// expired one hands over the rejoin command.
func TestCheckCredFileFactsAreIndependentOfTheState(t *testing.T) {
	writeCred := func(t *testing.T, credStr string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "cred")
		if err := os.WriteFile(path, []byte(credStr+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("a fresh credential is ok", func(t *testing.T) {
		_, credStr := renewIssue(t, 365*24*time.Hour, time.Now().UTC())
		doc, code := runCheckForJSON(t, t.TempDir(), writeCred(t, credStr))
		cred := doc["credential"].(map[string]any)
		if cred["status"] != checkStatusOK {
			t.Fatalf("a fresh credential is %v, want ok:\n%v", cred["status"], doc)
		}
		if cred["cred_file_ok"] != true {
			t.Fatalf("a present file must report cred_file_ok true (false is a REPORTED fact, absence is not): %v", cred)
		}
		if cred["cred_id"] == "" || cred["cred_ttl"] == "" || cred["cred_expires_at"] == "" {
			t.Fatalf("the credential facts are incomplete: %v", cred)
		}
		// The state directory does not exist: the state section fails and
		// the exit code is 2 — the credential fact ran anyway.
		state := doc["state"].(map[string]any)
		if state["status"] != checkStatusFail {
			t.Fatalf("the state section is %v, want fail (the directory does not exist)", state["status"])
		}
		if code != 2 {
			t.Fatalf("a missing state directory must exit 2, got %d", code)
		}
	})

	t.Run("a credential inside the rotate window is a warn", func(t *testing.T) {
		_, credStr := renewIssue(t, 3*24*time.Hour, time.Now().UTC())
		doc, _ := runCheckForJSON(t, t.TempDir(), writeCred(t, credStr))
		cred := doc["credential"].(map[string]any)
		if cred["status"] != checkStatusWarn {
			t.Fatalf("a credential with 3 days left is %v, want warn:\n%v", cred["status"], doc)
		}
		if !strings.Contains(cred["hint"].(string), "cmesh cred create") {
			t.Fatalf("the rotate warn carries no next step:\n%v", cred)
		}
	})

	t.Run("an expired credential fails and names the rejoin", func(t *testing.T) {
		_, credStr := renewIssue(t, time.Hour, time.Now().UTC().Add(-2*time.Hour))
		doc, _ := runCheckForJSON(t, t.TempDir(), writeCred(t, credStr))
		cred := doc["credential"].(map[string]any)
		if cred["status"] != checkStatusFail {
			t.Fatalf("an expired credential is %v, want fail:\n%v", cred["status"], doc)
		}
		if !strings.Contains(cred["hint"].(string), rejoinCommand) {
			t.Fatalf("the expired credential does not hand over the rejoin command:\n%v", cred)
		}
	})

	t.Run("a missing credential file fails", func(t *testing.T) {
		doc, _ := runCheckForJSON(t, t.TempDir(), filepath.Join(t.TempDir(), "gone"))
		cred := doc["credential"].(map[string]any)
		if cred["status"] != checkStatusFail {
			t.Fatalf("a missing credential file is %v, want fail:\n%v", cred["status"], doc)
		}
		if cred["cred_file_ok"] != false {
			t.Fatalf("a missing file must report cred_file_ok FALSE — false is a reported fact: %v", cred)
		}
	})
}

// runCheckForJSON runs check with --state and --cred-file and parses the
// JSON report. The state directory is created fresh by the caller.
func runCheckForJSON(t *testing.T, dir, credPath string) (map[string]any, int) {
	t.Helper()
	var raw string
	var code int
	raw = captureStdout(t, func() {
		e := Run([]string{"check", "--state", dir, "--device-passphrase", "unused-here",
			"--cred-file", credPath, "--json"})
		var exit ExitError
		if !errors.As(e, &exit) {
			t.Fatalf("check did not return an ExitError: %v", e)
		}
		code = exit.Code
	})
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("the JSON report does not parse:\n%s", raw)
	}
	return doc, code
}
