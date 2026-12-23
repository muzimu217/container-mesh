// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// DEF-2's other half: the record itself is GONE. An older version wrote a
// default network's configuration back without the credential marker on
// its first restart (runJoinNetworkGroup's own comment carries the
// history), so an upgraded device re-enters with an EMPTY record:
// joinedByCredentialRecord answers false, the renewal loop never starts,
// and the loop's warning never fires — the silence the rc7 fix could not
// reach. This guard pins the start-up warning that shape now gets: what is
// off, that an older version caused it, and the one command that brings
// renewal back. The process must stay up, the same as the loop's warning.
//
// THE MUTATION THAT MAKES THIS RED. Delete the empty-record warning in
// runJoinNetworkGroup (the `savedEntry == ""` branch): the re-entry below
// then prints nothing, and the waitFor times out with the start-up
// warning absent. Deleting the LOOP's warning instead does not turn this
// test red — the loop never starts on this shape — which is exactly why
// the shape needs its own warning and its own guard.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

func TestReentryWithAScrubbedRecordWarnsThatRenewalIsOff(t *testing.T) {
	stderr := newLiveStderr(t)
	// The re-entry will dial the saved discovery address; a dead local
	// port keeps the test hermetic — the announce retries, the process
	// stays up, and nothing real is contacted.
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = renewRouteTransport(t, map[string]string{"mesh.example": "127.0.0.1:1"})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	joins := useRenewJoins(t)

	// The state an OLD version left behind: a device identity and a
	// discovery configuration WITHOUT the record — the invite is empty,
	// while the account and the anchor address are present, which is all
	// the re-entry needs to reach the member loop.
	root := t.TempDir()
	if _, err := ensureDeviceIdentity(root, renewPass); err != nil {
		t.Fatalf("could not create the device identity: %v", err)
	}
	acct, err := identity.GenerateAccount()
	if err != nil {
		t.Fatalf("could not generate the account for the saved configuration: %v", err)
	}
	cfg := discoveryConfig{
		AccountID:      string(acct.ID()),
		AccountPub:     []byte(acct.PublicKey()),
		DiscoveryAddrs: []string{"mesh.example:18090"},
		SavedAt:        time.Now(),
	}
	blob, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("could not marshal the scrubbed configuration: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "discovery.json"), blob, 0o600); err != nil {
		t.Fatalf("could not write the scrubbed configuration: %v", err)
	}

	reentry := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass})
	out := stderr.waitFor(t, "does not record how this device joined", 30*time.Second)
	if out == "" {
		select {
		case <-reentry.done:
			t.Fatalf("the re-entry ended on its own instead of staying a member process: %v", reentry.err)
		default:
		}
		t.Fatalf("a re-entry with a scrubbed record printed no start-up warning; stderr:\n%s", stderr.String())
	}
	for _, want := range []string{
		"WARNING",
		"does not record how this device joined",
		"an older version erased that record",
		"Certificate renewal is disabled",
		rejoinCommand,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the scrubbed-record warning is missing %q; stderr:\n%s", want, out)
		}
	}
	// The loop's own warning must NOT fire for this shape: the record is
	// empty, so the loop never starts — this device's warning is the
	// start-up one, and a loop warning here would mean the record
	// decision broke. The phrase checked is the loop warning's DISTINCTIVE
	// line, not the generic words: the start-up warning legitimately says
	// "Certificate renewal is disabled" and must not trip this check.
	if strings.Contains(stderr.String(), "this saved-state re-entry carries no credential") {
		t.Fatalf("a scrubbed record started the renewal loop's warning; the empty record must keep the loop off — stderr:\n%s", stderr.String())
	}
	select {
	case <-reentry.done:
		t.Fatalf("the re-entry ended after printing the warning instead of staying a member process: %v", reentry.err)
	default:
	}
	joins.stop(t)
}
