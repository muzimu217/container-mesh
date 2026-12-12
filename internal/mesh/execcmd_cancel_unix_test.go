// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build !windows

package mesh

// A caller that goes away over a REAL connection — a direct link and a
// relayed one — stops its command. On a real transport "gone" is not a
// half-close the test arranges: it is the connection closing under the
// member's read, and the member has to notice it there.

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestTheJoinConnectionKeepsItsStreamCreditWhenExecsEnd: the walk of
// TestTheJoinConnectionKeepsItsStreamCreditWhenRelaysEnd, over exec sessions
// — and half of them cut short, the shape only exec has (the caller vanishes,
// the member kills the command and aborts the session).
//
// Every relayed session takes a stream on the member's ONE join connection,
// and quic-go grants a hundred. A stream's credit comes back only when both
// of its halves are done, so an exec session that ended without completing
// the stream would spend one credit for ever, and the hundred-and-first
// command to that member would time out like a network fault.
//
// ★ A STALLED HANDSHAKE IS RETRIED, AND THE RETRY CANNOT HIDE THE DEFECT. ★
//
// Each round dials a fresh connection to the trunk, and on a loaded machine
// one of those handshakes can starve past the idle budget — observed at
// round 77 of a run on a machine at load 28, with "timeout: no recent
// network activity". That is the machine: it happened on the requester's own
// new connection, where no stream of the join connection was ever taken.
// The defect's signature is different and persistent: from round 101 the
// trunk's own answer times out, again on every retry. So a stalled round is
// redone (at most three times) and does not count, and anything else fails
// the walk at once. Same reasoning as dialRelayWithStallRetry in
// relaytrunk_streamcredit_test.go.
func TestTheJoinConnectionKeepsItsStreamCreditWhenExecsEnd(t *testing.T) {
	f := newRelayExecFixture(t)
	f.joinBobForExec(t, ListenerConfig{})
	helperMemberEnv(t, 0)

	const rounds = 120
	stalls := 0
	for i := 0; i < rounds; {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		argv := helperArgv("echo")
		var established func()
		if i%2 == 1 {
			// A command that never ends on its own, and a caller that
			// leaves as soon as the request is out.
			argv = []string{"sh", "-c", "sleep 30"}
			established = cancel
		}
		var out bytes.Buffer
		_, err := f.execFromAlice(ctx, argv, &out, nil, established)
		cut := established != nil
		cancel()
		if !cut && err != nil && strings.Contains(err.Error(), "no recent network activity") && stalls < 3 {
			stalls++
			t.Logf("round %d: a handshake stalled (%v); redone", i+1, err)
			time.Sleep(250 * time.Millisecond)
			continue
		}
		if !cut && err != nil {
			t.Fatalf("round %d of %d failed: %v (the join connection had carried %d exec sessions)", i+1, rounds, err, i)
		}
		i++
	}
	if n := f.joiners.Count(); n != 1 {
		t.Fatalf("the join connection did not survive the walk: %d joiners left", n)
	}
	deadline := time.Now().Add(10 * time.Second)
	for f.trunk.FlowCount() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the trunk still carries %d flows after the walk", f.trunk.FlowCount())
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Past the hundred-stream line, the member still takes a command.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	if code, err := f.execFromAlice(ctx, helperArgv("echo", "still-here"), &out, nil, nil); err != nil || code != 0 || out.String() != "out still-here\n" {
		t.Fatalf("after %d exec sessions: code %d, err %v, stdout %q", rounds, code, err, out.String())
	}
}

// firstPid waits for the command's first output and reads it as a pid.
func firstPid(t *testing.T, ch <-chan []byte) int {
	t.Helper()
	select {
	case b := <-ch:
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Fatalf("the command printed %q, want a pid", b)
		}
		return pid
	case <-time.After(execTestBudget):
		t.Fatal("the command printed nothing")
		return 0
	}
}

// assertCallerCancelStopsTheCommand asks `run` for the heartbeat command
// with a context, waits until the child is really going, cancels, and checks
// that the caller returns and the child stops.
func assertCallerCancelStopsTheCommand(t *testing.T, run func(ctx context.Context, argv []string, out io.Writer) error) {
	t.Helper()
	helperMemberEnv(t, 0)
	hb := filepath.Join(t.TempDir(), "heartbeat")
	argv := shellHeartbeat(t, hb, "wait")
	out := &chanWriter{ch: make(chan []byte, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, argv, out) }()
	pid := firstPid(t, out.ch)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	// The control: the child IS running before the caller goes away.
	waitHeartbeat(t, hb, true)

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a command that was cut off was reported as a success")
		}
	case <-time.After(execTestBudget):
		t.Fatal("the caller's command did not return after its context was cancelled")
	}
	waitHeartbeat(t, hb, false)
	waitProcessGone(t, pid)
}

// TestExecStopsTheCommandWhenTheCallerCancels: a direct link.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In SendExec, drop the `closeLink()` call in the goroutine that watches
// ctx: the caller stays blocked in its read, and the member never learns
// that its caller is gone.
func TestExecStopsTheCommandWhenTheCallerCancels(t *testing.T) {
	f := newDirectFixture(t)
	l := startListener(t, f)
	cfg := execDialFromBob(f, l.BoundAddrs())
	assertCallerCancelStopsTheCommand(t, func(ctx context.Context, argv []string, out io.Writer) error {
		_, err := SendExec(ctx, cfg, argv, out, nil, nil)
		return err
	})
}

// TestExecStopsTheCommandWhenTheCallerCancelsOverARelay: the same, through a
// trunk. A requester that vanishes has to surface at the TARGET as the end of
// its session — if it surfaced as a quiet stream, the command would run on.
func TestExecStopsTheCommandWhenTheCallerCancelsOverARelay(t *testing.T) {
	f := newRelayExecFixture(t)
	f.joinBobForExec(t, ListenerConfig{})
	assertCallerCancelStopsTheCommand(t, func(ctx context.Context, argv []string, out io.Writer) error {
		_, err := f.execFromAlice(ctx, argv, out, nil, nil)
		return err
	})
}
