// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// These guards pin the four multi-network join contracts that shipped with
// no tests at all (the E2E in multihoming_test.go covers the happy path;
// these cover the refusals and the failure half). Each red came from a
// mutation of the guard it pins, recorded in ROUND-LOG ㉘.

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

	// A fresh beta (no identity yet) has nothing to compare: accepted.
	if err := refuseSharedIdentity(root, netBDir, "beta", pass); err != nil {
		t.Fatalf("a fresh network directory must be accepted: %v", err)
	}

	// The same key copied into beta is refused, naming both networks.
	if err := dev.Save(filepath.Join(netBDir, "device.json"), pass); err != nil {
		t.Fatal(err)
	}
	err = refuseSharedIdentity(root, netBDir, "beta", pass)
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
	if err := refuseSharedIdentity(root, netBDir, "beta", pass); err != nil {
		t.Fatalf("a distinct key per network must be accepted: %v", err)
	}

	// Best-effort by design: an other-directory device that answers to a
	// DIFFERENT passphrase cannot be compared and is skipped, not an error.
	secretDev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := secretDev.Save(filepath.Join(netADir, "device.json"), "other-pass-2"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(netBDir, "device.json"), []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	// beta's own file is corrupted (unreadable under any pass) → skipped;
	// alpha's device answers to a different pass → also skipped. Nothing
	// comparable: the refusal cannot fire, and that must not be an error.
	if err := refuseSharedIdentity(root, netBDir, "beta", pass); err != nil {
		t.Fatalf("uncomparable directories are skipped by design, not refused: %v", err)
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
}

// TestMultiNetworkJoinFailsFastWhenOneNetworkCannotEnroll: half a
// multi-network join is worse than none — the operator would believe the
// machine is in networks it never reached. One network's enrollment
// rejection must cancel the sibling that DID join (bounded graceful leave)
// and surface the rejection as the join's error.
func TestMultiNetworkJoinFailsFastWhenOneNetworkCannotEnroll(t *testing.T) {
	// The healthy network: a real anchor with auto-approval.
	okAnchor := startMultiNetAnchor(t, "ok.example")
	// The failing network: reachable discovery, but enrollment is rejected
	// AFTER a delay, so the healthy network joins FIRST and then gets
	// cancelled — the fail-fast cancel of an already-joined sibling is the
	// half this guard exists to pin.
	badAnchor := startMultiNetAnchor(t, "bad.example")
	badAnchor.srv.SetEnrollHandler(func(req discovery.EnrollRequest) discovery.EnrollResponse {
		time.Sleep(1500 * time.Millisecond) // let the healthy sibling join first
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
	deadline := time.Now().Add(30 * time.Second)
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
	if elapsed := time.Since(started); elapsed > 90*time.Second {
		t.Fatalf("fail-fast did not bound the run: %v", elapsed)
	}
}
