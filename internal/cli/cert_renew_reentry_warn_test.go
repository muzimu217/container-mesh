// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// D-1: a saved-state re-entry carries no credential, so certRenewLoop has
// nothing to renew WITH — the loop returns and renewal stays off. What it
// must not do is stay SILENT about it: the member runs with its renewal
// quietly off, its certificate runs to expiry, and the anchor then answers
// every request with 401 — the real-machine finding counted 17,546 announce
// failures and not one line saying why. This guard holds one sentence of
// that warning to the operator's face, on the files a real join wrote.
//
// THE RE-ENTRY HERE IS EARLY, ON PURPOSE. The guard below does not lapse
// the certificate the way TestBareReentryAfterALapsedCertificateNamesThe-
// RejoinCommand does: the warning is about a CAPABILITY the process never
// had, so it must fire the moment the process starts — months before the
// 401s would. A warning that waits for the outage it predicts is not a
// warning.
//
// THE TWO ARMS OF THIS GUARD.
//
//   - red: night-b plus this test on base 3d7a571, with the D-1 fix
//     reverted — this file ALONE on a clean base does not even compile (it
//     pins renewRejoin and drives the join fixtures night-b's guard file
//     defines), so the red run is night-b's tree with runJoinNetworkGroup's
//     start condition back to `if credJoined != nil`: a bare re-entry never
//     starts certRenewLoop at all, "renewal is disabled" never reaches
//     stderr, and the waitFor below times out.
//   - green: night-b (M5-18, second cut) plus the D-1 fix — the loop starts
//     on a re-entry whose saved record says credential, its cred==nil branch
//     prints the WARN, and every assertion below holds.
//
// ★ THE MUTATIONS THAT MAKE THIS RED. ★ (1) Revert runJoinNetworkGroup's
// start condition in internal/cli/joinnetwork.go to `if credJoined != nil`:
// the loop does not run on the re-entry and the wait times out. (2) Delete
// the log().Warn from certRenewLoop's cred==nil branch in
// internal/cli/discovery.go, restoring the silent return: same timeout,
// and the recovery-command check never runs.

import (
	"strings"
	"testing"
	"time"
)

// TestBareReentryWithoutACredentialWarnsThatRenewalIsDisabled joins for
// real, stops, and starts the member again the way an operator restarts a
// service — `cmesh join --state <dir>`, no credential. The process must say
// ON STDERR that its certificate renewal is off, what that costs (401 at
// expiry), and the command that brings renewal back — and then keep running
// as the member process it is: the warning changes nothing, it only speaks.
func TestBareReentryWithoutACredentialWarnsThatRenewalIsDisabled(t *testing.T) {
	// The capture comes first, so it is released LAST (cleanups are
	// last-in, first-out) — after the joins have stopped and the transport
	// hook is back. The hook is installed before any join exists and
	// restored only after the last one is gone.
	stderr := newLiveStderr(t)
	anchor := newRenewAnchor(t, nil, nil, 5)
	oldTransport := discoveryClientTransportHook
	discoveryClientTransportHook = renewRouteTransport(t, map[string]string{"mesh.example": anchor.target})
	t.Cleanup(func() { discoveryClientTransportHook = oldTransport })
	joins := useRenewJoins(t)

	// --- The join, for real: `cmesh join --cred` writes the state a member
	// keeps. The identity is created first so the device ID is known.
	root := t.TempDir()
	dev, err := ensureDeviceIdentity(root, renewPass)
	if err != nil {
		t.Fatalf("could not create the device identity: %v", err)
	}
	first := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass, "--cred", anchor.credStr})
	renewWaitFor(t, "the credential join to enrol the device", 30*time.Second, first,
		func() bool { return anchor.members.Contains(dev.ID()) })
	joins.stop(t)
	if got := renewSavedEntry(t, root); got != "credential" {
		t.Fatalf("the credential join did not record how it joined (saved entry %q): the re-entry below could not tell a credential device from an invite one, and the loop would never start", got)
	}

	// --- The re-entry: the member process starts again with no credential.
	// The certificate is still VALID here — no lapsed mint, no 401 — which
	// is the point: the warning is about the renewal the process will never
	// do, not about an outage that has already happened.
	reentry := joins.start([]string{"join", "--state", root, "--device-passphrase", renewPass})
	out := stderr.waitFor(t, "renewal is disabled", 30*time.Second)
	if out == "" {
		// Two different failures share this timeout; say which one it is.
		select {
		case <-reentry.done:
			t.Fatalf("the bare re-entry ended on its own instead of staying a member process: %v", reentry.err)
		default:
		}
		t.Fatalf("a bare re-entry with no credential printed no renewal-disabled warning; stderr:\n%s", stderr.String())
	}
	// The four things the warning owes the operator: what is off, why (the
	// re-entry restored the device but no credential), what it costs (the
	// anchor answers 401 once the certificate lapses), and the command that
	// restores renewal. The command is pinned to renewRejoin's VALUE, the
	// way every other guard in this change pins it.
	for _, want := range []string{
		"renewal is disabled",
		"re-entry carries no credential",
		"401",
		renewRejoin,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the re-entry's warning is missing %q; stderr:\n%s", want, out)
		}
	}
	// The warning changed nothing, so the process must still be up — a
	// panic in the re-entry would end it here (and a panic anywhere would
	// end this test process, which is its own proof). The final stop below
	// is the last word: every join this test started must return nil.
	select {
	case <-reentry.done:
		t.Fatalf("the re-entry ended after printing the warning instead of staying a member process: %v", reentry.err)
	default:
	}
	joins.stop(t)
	renewAssertNoCredential(t, stderr.String(), anchor.credStr)

	// The re-entry writes the configuration back. It must keep the record
	// of how this device joined: erase it, and the NEXT restart never starts
	// the loop, so the warning fires exactly once and then the silence is
	// back.
	if got := renewSavedEntry(t, root); got != "credential" {
		t.Fatalf("the re-entry erased the record of how this device joined (saved entry %q): the next restart would never start the loop, and the warning would be gone", got)
	}
	// Exactly once: the warning belongs to the loop's single nil branch,
	// and the loop starts once and returns. A second copy would mean the
	// loop restarted — a behavior change hiding behind the same words.
	if got := strings.Count(stderr.String(), "renewal is disabled"); got != 1 {
		t.Fatalf("the renewal-disabled warning printed %d times, want exactly 1; stderr:\n%s", got, stderr.String())
	}
}
