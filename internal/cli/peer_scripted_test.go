// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// Guards for the scripted use of the pair tool (cm send / cm recv):
//
//  1. a stderr that is not a terminal must receive NO progress frames —
//     every "\r…%…" redraw becomes its own line in a capture, so one
//     long transfer turns into pages of noise;
//  2. a terminal keeps the frames, with the final newline only at
//     completion;
//  3. a positional argument left over after flag parsing is a usage
//     error (exit 2), not something the command silently drops — the
//     "--stay false" space form used to leave the session open while
//     discarding the value.

// The relay the guards point at: a port in the test range where nothing
// listens, so a command that starts dialling instead of failing up front
// is easy to recognise.
const strayArgGuardRelay = "ws://127.0.0.1:24199/ws"

// runUnderWatchdog runs fn and fails the test if it has not returned
// within 10 seconds. The usage guards below must return immediately; on
// the defect they guard against the command instead starts a session
// (dial, refuse, retry) and never comes back.
func runUnderWatchdog(t *testing.T, fn func() error) error {
	t.Helper()
	type result struct{ err error }
	ch := make(chan result, 1)
	go func() { ch <- result{fn()} }()
	select {
	case r := <-ch:
		return r.err
	case <-time.After(10 * time.Second):
		t.Fatal("the command is still running after 10s: the stray positional " +
			"argument was silently dropped and a session started instead of " +
			"failing with a usage error")
		return nil
	}
}

// exitCode2 extracts the exit code from a usage error, failing the test
// when the command returned some other failure shape.
func exitCode2(t *testing.T, err error) int {
	t.Helper()
	var ee ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("expected an ExitError, got %T: %v", err, err)
	}
	if ee.Code != 2 {
		t.Fatalf("expected exit code 2 for a usage error, got %d: %v", ee.Code, err)
	}
	return ee.Code
}

func TestTheProgressPrinterIsSilentWhenTheOutputIsNotATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer r.Close()

	stderrIsTerminal = func(*os.File) bool { return false }
	t.Cleanup(func() { stderrIsTerminal = defaultStderrIsTerminal })
	print := progressPrinter(w)

	// Many callbacks, including repeated percentages and the completion
	// one: none of them may write a byte.
	for i := int64(0); i <= 100; i++ {
		print(i, 100)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close write end: %v", err)
	}
	buf, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read captured output: %v", err)
	}
	if len(buf) != 0 {
		t.Fatalf("a non-terminal stderr received %d bytes of progress frames: "+
			"a capture gets one transfer's worth of noise instead of silence "+
			"(first frame %q)", len(buf), string(buf[:min(len(buf), 40)]))
	}
}

func TestTheProgressPrinterDrawsFramesOnlyOnATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer r.Close()

	stderrIsTerminal = func(*os.File) bool { return true }
	t.Cleanup(func() { stderrIsTerminal = defaultStderrIsTerminal })
	print := progressPrinter(w)

	// Three frames whose percentages differ (the throttle only suppresses
	// redraws within the same percentage), the last one completing.
	print(0, 100)
	print(50, 100)
	print(100, 100)
	if err := w.Close(); err != nil {
		t.Fatalf("close write end: %v", err)
	}
	buf, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read captured output: %v", err)
	}
	if len(buf) == 0 {
		t.Fatal("a terminal stderr received no progress frames at all: the " +
			"interactive redraw went missing")
	}
	if !strings.Contains(string(buf), "\r") {
		t.Fatalf("the frames on a terminal are not single-line redraws "+
			"(no \\r in %q)", string(buf))
	}
	// The final newline belongs to the completed frame and only to it.
	if newlines := strings.Count(string(buf), "\n"); newlines != 1 {
		t.Fatalf("expected exactly one newline (at completion), got %d in %q",
			newlines, string(buf))
	}
	if !strings.HasSuffix(string(buf), "\n") {
		t.Fatalf("the completed frame does not end the line: %q", string(buf))
	}
}

// The default detection is the stdlib char-device check on the file's
// Stat mode. A pipe is not a character device, which is exactly the
// shape a captured stderr has; this locks the default in without a pty.
func TestTheTerminalCheckTreatsAPipeAsNotATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	if stderrIsTerminal(w) {
		t.Fatal("a pipe was classified as a terminal: a captured stderr " +
			"would get progress frames again")
	}
}

func TestSendTreatsAStrayPositionalArgumentAsAUsageError(t *testing.T) {
	err := runUnderWatchdog(t, func() error {
		return runSend([]string{
			"--relay", strayArgGuardRelay, "--code", "guard",
			"--stay", "false", // space form: Go bool flags need '='
		})
	})
	exitCode2(t, err)
	if !strings.Contains(err.Error(), `unexpected argument "false"`) ||
		!strings.Contains(err.Error(), "--stay=false") {
		t.Fatalf("the error does not name the stray argument and the '=' "+
			"form the caller meant: %v", err)
	}
}

func TestSendRejectsAnyPositionalArgument(t *testing.T) {
	err := runUnderWatchdog(t, func() error {
		return runSend([]string{
			"notes.txt", "--relay", strayArgGuardRelay, "--code", "guard",
		})
	})
	exitCode2(t, err)
	if !strings.Contains(err.Error(), `unexpected argument "notes.txt"`) ||
		!strings.Contains(err.Error(), "send takes no positional arguments") {
		t.Fatalf("the error does not name the stray argument: %v", err)
	}
}

func TestRecvTreatsAStrayPositionalArgumentAsAUsageError(t *testing.T) {
	err := runUnderWatchdog(t, func() error {
		return runRecv([]string{
			"--relay", strayArgGuardRelay, "--code", "guard",
			"--stay", "false",
		})
	})
	exitCode2(t, err)
	if !strings.Contains(err.Error(), `unexpected argument "false"`) ||
		!strings.Contains(err.Error(), "--stay=false") {
		t.Fatalf("the error does not name the stray argument and the '=' "+
			"form the caller meant: %v", err)
	}
}

func TestRecvRejectsAnyPositionalArgument(t *testing.T) {
	err := runUnderWatchdog(t, func() error {
		return runRecv([]string{
			"notes.txt", "--relay", strayArgGuardRelay, "--code", "guard",
		})
	})
	exitCode2(t, err)
	if !strings.Contains(err.Error(), `unexpected argument "notes.txt"`) ||
		!strings.Contains(err.Error(), "recv takes no positional arguments") {
		t.Fatalf("the error does not name the stray argument: %v", err)
	}
}
