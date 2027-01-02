// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// The two-network E2E covers successful enrollment. These tests also cover
// refusals and entry failures.

// TestRefuseSharedIdentityKeepsOneKeyPerNetwork: two networks on one
// machine must never hold the same device key — revoking the device in one
// network could not spare the other if they shared it. The comparison is
// best-effort BY DESIGN: a directory whose device answers to a different
// passphrase cannot be compared and is skipped, not an error.
func TestRefuseSharedIdentityKeepsOneKeyPerNetwork(t *testing.T) {
	pass := "guard-pass-1"
	root := t.TempDir()
	netADir := filepath.Join(root, "groups", "alpha")
	netBDir := filepath.Join(root, "groups", "beta")
	for _, dir := range []string{netADir, netBDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := dev.Save(filepath.Join(netADir, "device.json"), pass); err != nil {
		t.Fatal(err)
	}

	// Re-entry must compare the actual identity before opening discovery.
	// The verdict ledger arguments stay nil: every case below fails before
	// a discovery client exists, so nothing announces and nothing waits.
	joinBeta := func() error {
		return runJoinNetworkGroup(t.Context(), root, joinNetworkSpec{Name: "beta"}, pass, joinAnnounceOpts{}, true, false, "", nil, nil)
	}
	if err := joinBeta(); err == nil || !strings.Contains(err.Error(), "needs the device identity") {
		t.Fatalf("re-entry without a device must fail before discovery: %v", err)
	}

	// The same key copied into beta is refused, naming both networks.
	if err := dev.Save(filepath.Join(netBDir, "device.json"), pass); err != nil {
		t.Fatal(err)
	}
	err = joinBeta()
	if err == nil {
		t.Fatal("the same device key in two networks must be refused")
	}
	for _, want := range []string{"beta", "alpha", dev.ID().String()} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the shared-identity refusal must name %q:\n%v", want, err)
		}
	}

	// A DIFFERENT key in beta is the whole point of the feature: accepted.
	other, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Save(filepath.Join(netBDir, "device.json"), pass); err != nil {
		t.Fatal(err)
	}
	if err := joinBeta(); err == nil || !strings.Contains(err.Error(), "no saved join configuration") {
		t.Fatalf("distinct keys should reach the saved configuration check: %v", err)
	}

	// Only the other network is unreadable. The local identity is valid.
	if err := other.Save(filepath.Join(netADir, "device.json"), pass+"-other"); err != nil {
		t.Fatal(err)
	}
	if err := joinBeta(); err == nil || !strings.Contains(err.Error(), "no saved join configuration") {
		t.Fatalf("an unreadable sibling must not block re-entry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(netBDir, "device.json"), []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := joinBeta(); err == nil || !strings.Contains(err.Error(), "not an identity file") {
		t.Fatalf("a corrupt local device must fail before discovery: %v", err)
	}
}

// A single named network with a credential takes the listener-capable
// path, not runJoinNetworkGroup. Check that it also refuses before enrollment.
func TestNamedJoinChecksIdentityBeforeEnrollment(t *testing.T) {
	anchor := startMultiNetAnchor(t, "beta.example")
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = multiNetDiscoveryTransport(t, map[string]string{"beta.example": anchor.target})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	root := t.TempDir()
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, filepath.Join(root, "groups", "beta")} {
		if err := dev.Save(filepath.Join(dir, "device.json"), multiNetPass); err != nil {
			t.Fatal(err)
		}
	}
	err = Run([]string{"join", "--state", root, "--device-passphrase", multiNetPass,
		"--network", "beta=" + anchor.credStr, "--once", "--timeout", "5s"})
	if anchor.members.Contains(dev.ID()) {
		t.Fatal("the anchor enrolled a device already used by the default network")
	}
	if err == nil || !strings.Contains(err.Error(), "same device identity") || !strings.Contains(err.Error(), "network default") {
		t.Fatalf("expected a conflict with the default network, got %v", err)
	}
}

// TestMultiNetworkJoinRejectsServingFlags: stage one of the multi-network
// join is OUTBOUND only, and every inbound-reachability flag is a lie the
// operator would discover from a peer's side. Each flag is refused with its
// own reason; a join that asks for none of them is accepted.
func TestMultiNetworkJoinRejectsServingFlags(t *testing.T) {
	cases := []struct {
		what              string
		listen, endpoints int
		relayTrunk, once  bool
		want              string
	}{
		{"--listen", 1, 0, false, false, "OUTBOUND only"},
		{"--endpoint", 0, 1, false, false, "nothing to announce"},
		{"--relay-trunk", 0, 0, true, false, "per network"},
		{"--once", 0, 0, false, true, "once"},
	}
	for _, tc := range cases {
		err := rejectMultiNetworkServingFlags(tc.listen, tc.endpoints, tc.relayTrunk, tc.once)
		if err == nil {
			t.Fatalf("%s must be refused on a multi-network join", tc.what)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s refusal must explain itself (%q):\n%v", tc.what, tc.want, err)
		}
	}
	if err := rejectMultiNetworkServingFlags(0, 0, false, false); err != nil {
		t.Fatalf("an outbound-only multi-network join must be accepted: %v", err)
	}
	// The refusal must also hand the re-entering operator the escape
	// hatch: dropping the flags brings the same join back to life (the
	// field report that named this shape is group post 696 §3).
	if hint := rejectMultiNetworkServingFlags(1, 0, false, false); !strings.Contains(hint.Error(), "drop these flags") {
		t.Fatalf("the refusal must tell the operator the flags can simply be dropped:\n%v", hint)
	}
}

// TestMultiNetworkJoinFailsFastWhenOneNetworkCannotEnroll: half a
// multi-network join is worse than none — the operator would believe the
// machine is in networks it never reached. One network's enrollment
// rejection must cancel the sibling that DID join (bounded graceful leave)
// and surface the rejection as the join's error.
func TestMultiNetworkJoinFailsFastWhenOneNetworkCannotEnroll(t *testing.T) {
	// The failing anchor below holds its refusal until the healthy sibling's
	// join narration shows up, and that narration goes to os.Stderr. The
	// capture is installed before the anchors, so its cleanup runs after
	// theirs: os.Stderr is put back only once the anchors are closed.
	live := newLiveStderr(t)
	// The healthy network: a real anchor with auto-approval.
	okAnchor := startMultiNetAnchor(t, "ok.example")
	// The failing network: reachable discovery, but enrollment is rejected
	// only once the healthy network has JOINED, and the sibling is cancelled
	// right after — the fail-fast cancel of an already-joined sibling is the
	// half this guard exists to pin.
	//
	// "Joined" is the sibling's own report of its first verified view —
	// runJoinNetworkGroup prints siblingJoined the moment cl.Joined() turns
	// true — and not its saved config: the config is written before the
	// sibling's client starts, and a refusal landing in between cancels a
	// sibling that holds no view yet, which takes the other branch of its
	// loop, the one without the graceful leave.
	//
	// The budget is the same allowance the test gives the sibling's saved
	// config further down, and it stays under enrollTimeout (60s): the joiner
	// has to receive the anchor's refusal, not its own request timing out.
	badAnchor := startMultiNetAnchor(t, "bad.example")
	const siblingJoined = "[ok] in the network: this device is a member"
	const siblingJoinBudget = 30 * time.Second
	// refusedAfterJoin carries the handler's one verdict — whether the
	// sibling's line was there when it refused — to the test, which reads it
	// only after the join has returned.
	refusedAfterJoin := make(chan bool, 1)
	badAnchor.srv.SetEnrollHandler(func(req discovery.EnrollRequest) discovery.EnrollResponse {
		deadline := time.Now().Add(siblingJoinBudget)
		for !strings.Contains(live.String(), siblingJoined) && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		sawJoin := strings.Contains(live.String(), siblingJoined)
		select {
		case refusedAfterJoin <- sawJoin:
		default:
		}
		return discovery.EnrollResponse{OK: false, Message: "guard: enrollment refused by test"}
	})
	// Production keeps the egress policy; a test that opts into loopback
	// anchors drops it explicitly (same convention as the E2E above).
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = multiNetDiscoveryTransport(t, map[string]string{
		"ok.example":  okAnchor.target,
		"bad.example": badAnchor.target,
	})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })

	root := t.TempDir()
	badCredFile := filepath.Join(t.TempDir(), "bad.cred")
	if err := os.WriteFile(badCredFile, []byte(badAnchor.credStr), 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	started := time.Now()
	go func() {
		done <- Run([]string{
			"join", "--state", root, "--device-passphrase", multiNetPass,
			"--network", "ok=" + okAnchor.credStr,
			"--network", "bad=@" + badCredFile,
		})
	}()

	// The healthy network DID join: its group identity and saved config
	// land on disk before the cancellation tears it back down.
	groupDir := filepath.Join(root, "groups", "ok")
	deadline := time.Now().Add(siblingJoinBudget)
	joined := false
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(groupDir, "discovery.json")); err == nil {
			joined = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !joined {
		t.Fatal("the healthy sibling never joined; the fail-fast race cannot be observed")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a multi-network join with one enrollment refusal must fail, not half-succeed")
		}
		if !strings.Contains(err.Error(), "guard: enrollment refused by test") {
			t.Fatalf("the surfaced error must be the enrollment rejection:\n%v", err)
		}
	case <-time.After(90 * time.Second):
		t.Fatal("the multi-network join hung past its fail-fast budget")
	}
	// The refusal was ordered behind the sibling's join: when the cancel
	// reached the healthy network, its member held a verified view.
	select {
	case behind := <-refusedAfterJoin:
		if !behind {
			t.Fatalf("the enrollment refusal was not ordered behind the healthy sibling's join: "+
				"its join did not report a verified view (%q) within %s, so the cancel did not "+
				"provably reach a joined member", siblingJoined, siblingJoinBudget)
		}
	default:
		t.Fatal("the failing anchor's enrollment handler never recorded how it refused")
	}
	if elapsed := time.Since(started); elapsed > 90*time.Second {
		t.Fatalf("fail-fast did not bound the run: %v", elapsed)
	}
}

// TestParseJoinNetworkTrunk: the per-network trunk flag value carries three
// things — the network name, the trunk's UDP endpoint, and the trunk's
// device ID the join is pinned against. Any half of the value is a usage
// error, never a silent partial.
func TestParseJoinNetworkTrunk(t *testing.T) {
	id := "abc234567abc2345" // 16 chars of the device-ID alphabet
	name, endpoint, trunkID, err := parseJoinNetworkTrunk("alpha=127.0.0.1:4500," + id)
	if err != nil {
		t.Fatalf("a well-formed trunk value must parse: %v", err)
	}
	if name != "alpha" || endpoint != "127.0.0.1:4500" || trunkID != id {
		t.Fatalf("parsed = (%q, %q, %q)", name, endpoint, trunkID)
	}
	bad := []struct{ what, value string }{
		{"no name separator", "alpha127.0.0.1:4500," + id},
		{"no trunk device ID", "alpha=127.0.0.1:4500"},
		{"no endpoint", "alpha=," + id},
		{"bad network name", "ALPHA=127.0.0.1:4500," + id},
		{"bad device ID", "alpha=127.0.0.1:4500,not-a-device-id"},
	}
	for _, tc := range bad {
		if _, _, _, err := parseJoinNetworkTrunk(tc.value); err == nil {
			t.Fatalf("%s must be a usage error (got a clean parse)", tc.what)
		}
	}
}

// TestAttachTrunksRejectsOrphans: a trunk for a network the same join does
// not name would silently never connect — the operator would find out from
// a peer's side. Orphans are refused by name; a matching trunk lands on its
// spec; a name given twice is refused.
func TestAttachTrunksRejectsOrphans(t *testing.T) {
	id := "abc234567abc2345"
	specs := []joinNetworkSpec{{Name: "a"}, {Name: "b"}}
	out, err := attachTrunks(specs, []string{"b=10.0.0.9:4500," + id})
	if err != nil {
		t.Fatalf("a matching trunk must attach: %v", err)
	}
	if out[1].TrunkEndpoint != "10.0.0.9:4500" || out[1].TrunkID != id {
		t.Fatalf("the trunk landed on the wrong spec: %+v", out[1])
	}
	if out[0].TrunkEndpoint != "" {
		t.Fatalf("a network without a trunk must stay bare: %+v", out[0])
	}
	if _, err := attachTrunks(specs, []string{"c=10.0.0.9:4500," + id}); err == nil {
		t.Fatal("a trunk for an unjoined network name must be refused")
	} else if !strings.Contains(err.Error(), "c") {
		t.Fatalf("the orphan refusal must name the network:\n%v", err)
	}
	if _, err := attachTrunks(specs, []string{"a=10.0.0.9:4500," + id, "a=10.0.0.10:4500," + id}); err == nil {
		t.Fatal("two trunks on one network must be refused")
	}
}

// TestTheSavedConfigCarriesTheTrunk: a trunk join persists its trunk into
// the group's saved configuration, so a bare re-entry after a reboot comes
// back REACHABLE for relayed sessions instead of silently pure-outbound
// (the shape the adversarial review flagged as H2 for the endpoint field).
func TestTheSavedConfigCarriesTheTrunk(t *testing.T) {
	id := "abc234567abc2345"
	cfg := discoveryConfig{
		AccountID:      "acc",
		DiscoveryAddrs: []string{"127.0.0.1:18090"},
		TrunkEndpoint:  "10.0.0.9:4500",
		TrunkID:        id,
		SavedAt:        time.Now(),
	}
	blob, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var back discoveryConfig
	if err := json.Unmarshal(blob, &back); err != nil {
		t.Fatal(err)
	}
	if back.TrunkEndpoint != cfg.TrunkEndpoint || back.TrunkID != cfg.TrunkID {
		t.Fatalf("the trunk did not survive the save: %+v", back)
	}
	// A trunk-less join must not grow trunk keys: the omission rule keeps
	// old config files byte-shaped the way they were.
	bare, err := json.Marshal(discoveryConfig{AccountID: "acc"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bare), "trunk") {
		t.Fatalf("a trunk-less config must not carry trunk keys: %s", bare)
	}
}
