// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// M5-29 / R-6.9 ①: `cmesh update` — tell a member to update its own
// binary.
//
// The command carries a VERSION and a member; the member does the rest
// itself: it fetches that release from its own configured source,
// verifies the asset against the release's checksum list, checks the
// image is one this platform runs, swaps its binary (keeping the
// previous build beside it) and ends, so its supervisor starts the new
// build. --check stops before the swap: it answers "would this update
// succeed here" and touches nothing.
//
// What the trigger CANNOT do is hand the member bytes, a URL or a
// command — the member only moves to a release its own configuration
// points at. A member takes update sessions only when it was started
// with --update-ack; the refusal says so. The restart needs a
// supervisor (a systemd unit with Restart=, a container restart
// policy): a member with none has to be started again by hand, and the
// command says so.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
	"github.com/muzimu217/container-mesh/internal/selfupdate"
	"github.com/muzimu217/container-mesh/internal/version"
)

// remoteUpdateNotice is what a member prints when another member asks
// it to update itself: who, and what was asked — the audit mirror of
// remoteExecNotice, in the member's own log.
func remoteUpdateNotice(from identity.DeviceID, what string) {
	fmt.Fprintf(stderrSink(), "🔄 from %s: %s\n", from, what)
}

// leaveForUpdateExit ends the process so its supervisor can start the
// new build. It runs on a serving goroutine AFTER the session's exit
// frame is out; the pause is that frame's flush margin. Exit code 3 is
// the deal the shipped units sign up for (Restart=on-failure); a member
// with no supervisor stays down, and the line says so.
func leaveForUpdateExit(installed string) {
	fmt.Fprintf(stderrSink(), "🔄 update to %s installed: leaving so the supervisor can start the new build (exit code %d; without a supervisor, start this member again by hand)\n",
		installed, selfupdate.RestartExitCode)
	time.Sleep(300 * time.Millisecond)
	os.Exit(selfupdate.RestartExitCode)
}

// updateBootCheck is the start-of-join inspection: a rollback order is
// executed here (the previous build goes back, the process ends so the
// supervisor starts it), and a rollback notice is reported once.
func updateBootCheck(dir string) {
	st, err := selfupdate.Open(dir)
	if err != nil {
		return
	}
	b := st.InspectBoot()
	if b.Notice != nil {
		fmt.Fprintf(os.Stderr, "🔄 rolled back to the previous build: %s\n", b.Notice.Reason)
	}
	if !b.Rollback {
		return
	}
	if _, err := st.Rollback(b, "started again without confirming"); err != nil {
		fmt.Fprintf(os.Stderr, "cmesh: the update to %s never confirmed, and putting the previous build back failed: %v\n", b.Marker.Version, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "🔄 the update to %s never confirmed: the previous build is back on disk; exit code %d (or a plain restart) runs it\n",
		b.Marker.Version, selfupdate.RestartExitCode)
	os.Exit(selfupdate.RestartExitCode)
}

// updateFailStartup wraps a start failure with the update bookkeeping:
// while an update is pending the previous build goes back and the
// process exits into the supervisor; without one the cause is the
// failure, unchanged.
func updateFailStartup(dir string, cause error) error {
	st, err := selfupdate.Open(dir)
	if err != nil {
		return cause
	}
	rb, err := st.FailStartup(cause)
	if err != nil {
		return err
	}
	if rb != nil {
		fmt.Fprintf(os.Stderr, "🔄 the update to %s failed to start (%v): the previous build is back; exit code %d (or a plain restart) runs it\n",
			rb.Version, cause, selfupdate.RestartExitCode)
		os.Exit(selfupdate.RestartExitCode)
	}
	return cause
}

// updateConfirmPending closes a pending update as confirmed: the member
// is IN, on the new build. The rollback copy stays — it is the manual
// rollback point.
func updateConfirmPending(dir string) {
	st, err := selfupdate.Open(dir)
	if err != nil {
		return
	}
	e, err := st.Confirm()
	if err != nil {
		fmt.Fprintf(os.Stderr, "note: the update confirmation could not be recorded (%v); the pending marker will roll the update back at the next start\n", err)
		return
	}
	if e != nil {
		fmt.Fprintf(os.Stderr, "🔄 update to %s confirmed (previous build kept at <binary>.prev)\n", e.Version)
	}
}

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("device-passphrase", "", "passphrase for the device file (for scripting)")
	network := fs.String("network", "", "which network's state to use when this state directory holds several (default: the root itself)")
	check := fs.Bool("check", false, "ask the member to verify the release without installing anything: the release is fetched, checksummed and inspected, then deleted")
	timeout := fs.Duration("timeout", 10*time.Minute, "overall budget; a slow download needs real time")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if fs.NArg() != 2 {
		return ExitError{Code: 2, Err: errors.New(
			"usage: cmesh update [flags] [--check] <version> <deviceID> (the version and the device ID go last, in that order)")}
	}
	target := fs.Arg(0)
	if !version.IsRelease(target) {
		return ExitError{Code: 2, Err: fmt.Errorf("%q is not a release version (expected vX.Y.Z, e.g. v1.0.1)", target)}
	}
	member := identity.DeviceID(fs.Arg(1))
	if !member.Valid() {
		return ExitError{Code: 2, Err: fmt.Errorf("%q is not a valid device ID", fs.Arg(1))}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	hctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	dir, err := stateNetworkDir(*state, *network)
	if err != nil {
		return ExitError{Code: 2, Err: err}
	}
	sess, err := openMeshSession(hctx, dir, *pass, nil)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	eps, err := sess.resolveTarget(hctx, member)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}

	// The member's progress streams to this stderr as it happens: a
	// slow download shows movement, and a failure names its stage.
	code, err := mesh.SendUpdate(hctx, mesh.DialConfig{
		Device:    sess.dev,
		Resolver:  sess.resolver,
		Target:    member,
		Endpoints: eps,
		Picker:    sess.picker(),
	}, target, *check, os.Stderr)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	switch code {
	case 0:
		if *check {
			fmt.Fprintf(os.Stderr, "check ok: the member can update to %s (nothing was changed)\n", target)
		} else {
			// Unreachable today (an apply never returns 0), but a member
			// saying 0 means "done" and the answer is the same.
			fmt.Fprintf(os.Stderr, "done: the member reports %s installed\n", target)
		}
		return nil
	case selfupdate.RestartExitCode:
		fmt.Fprintf(os.Stderr, "installed: the member left the network to be restarted into %s\n", target)
		fmt.Fprintf(os.Stderr, "  a supervisor (systemd Restart=, a container restart policy) brings it back on the new build;\n")
		fmt.Fprintf(os.Stderr, "  a member with none must be started again by hand\n")
		return nil
	default:
		return ExitError{Code: code, Err: fmt.Errorf("the member reported exit code %d (the reason is in the progress above)", code)}
	}
}
