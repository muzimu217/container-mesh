// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build !windows

package mesh

// How a remote command ENDS, on the platforms that have process groups.
// These are the two endings that are not symmetric (see the head of
// execcmd.go), and each one is watched through a heartbeat rather than
// through the process table: a killed orphan may sit as a zombie until its
// new parent reaps it, and whether it does depends on the machine — but a
// process that is alive keeps writing, and one that is dead stops.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// shellHeartbeat asks for a shell command that starts the helper in
// heartbeat mode in the background and then does `then`:
//
//	"wait"    the command never ends on its own — the shape of a service
//	"exit 0"  the command ends at once and leaves the heartbeat running
//
// The shell is the remote command, so it leads the process group, and the
// heartbeat it starts is in that group with it (a non-interactive shell does
// not move background jobs into their own). That is the tree.
func shellHeartbeat(t *testing.T, hb, then string) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := fmt.Sprintf("%s -test.run=TestExecHelperProcess -test.paniconexit0=false heartbeat %s >/dev/null 2>&1 & echo $!; %s",
		shellQuote(exe), shellQuote(hb), then)
	return []string{"sh", "-c", cmd}
}

// shellQuote quotes s for sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// TestExecKillsTheProcessTreeWhenTheCallerGoesAway: a caller that vanishes
// takes its command with it — the command AND what it started.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In streamExec, drop the watcher goroutine's `cutShort()` call. The
// heartbeat keeps ticking after the caller is gone.
func TestExecKillsTheProcessTreeWhenTheCallerGoesAway(t *testing.T) {
	helperMemberEnv(t, 0)
	hb := filepath.Join(t.TempDir(), "heartbeat")
	s := startExecSession(t, ListenerConfig{})
	s.request(shellHeartbeat(t, hb, "wait"))

	// The command's first output is the pid of what it started.
	tag, payload := s.frame()
	if tag != ExecTagOut {
		t.Fatalf("the first frame is %q, want the heartbeat's pid on stdout", tag)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(payload)))
	if err != nil {
		t.Fatalf("the command printed %q, want a pid", payload)
	}
	// The control: the heartbeat IS running. Without this a kill that was
	// never needed would read as a kill that worked.
	waitHeartbeat(t, hb, true)

	s.caller.Close()
	if err := s.servedErr(); !errors.Is(err, errExecCallerGone) {
		t.Fatalf("the handler returned %v, want the caller-gone error", err)
	}
	waitHeartbeat(t, hb, false)
	waitProcessGone(t, pid)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
}

// TestExecLeavesTheBackgroundRunningWhenTheCommandEnds: the other ending. A
// command that finishes on its own may leave something running — starting a
// service is a legitimate thing to ask a member to do — and it keeps
// running.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In streamExec, call cutShort() before the wait whatever ended the wait.
// The heartbeat stops although the command ended normally.
func TestExecLeavesTheBackgroundRunningWhenTheCommandEnds(t *testing.T) {
	helperMemberEnv(t, 0)
	hb := filepath.Join(t.TempDir(), "heartbeat")
	s := startExecSession(t, ListenerConfig{})
	s.request(shellHeartbeat(t, hb, "exit 0"))
	stdout, stderr, code := s.answer()
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(stdout)))
	if err != nil {
		t.Fatalf("the command printed %q, want the pid of what it started", stdout)
	}
	if err := s.servedErr(); err != nil {
		t.Fatalf("a command that ended on its own is not a handler failure: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	// The session is over, and the command's child is still going.
	waitHeartbeat(t, hb, true)
}

// TestExecReportsASignalTheWayAShellDoes: a command that a signal ended
// exits 128 + the signal's number, not "-1" or some platform's own status.
func TestExecReportsASignalTheWayAShellDoes(t *testing.T) {
	s := startExecSession(t, ListenerConfig{})
	s.request([]string{"sh", "-c", "kill -TERM $$"})
	_, _, code := s.answer()
	if code != 128+int(syscall.SIGTERM) {
		t.Fatalf("a command ended by SIGTERM reported exit code %d, want %d", code, 128+int(syscall.SIGTERM))
	}
	if err := s.servedErr(); err != nil {
		t.Fatalf("a command that exited is not a handler failure: %v", err)
	}
}

// TestExecWaitsForABackgroundProcessThatHoldsTheOutput: the exit code is
// sent when the command's OUTPUT closes, not when the command exits. A
// background process that kept the pipes is waited for, and what it writes
// still reaches the caller — the way ssh behaves, and the reason such a
// process should send its output somewhere else.
//
// The assertion is on ORDER, not on a clock: "late" is written by the
// background process after the command itself has exited, and it arrives
// before the exit frame. The command is built so that order is a fact and
// not a race the scheduler could call either way: the shell writes
// "started" and exits AT ONCE, and the background subshell it leaves
// holding the pipe writes "late" a full two seconds later. (An earlier
// shape — `sleep 1; echo late & echo started` — had the SHELL sleep, so
// "late" and the exit landed in the same instant, and the guard caught the
// mutation below only one run in four.)
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In streamExec, send the exit frame when the command exits instead of when
// both pumps return — e.g. replace the `case <-pumped:` wait with a short
// timer. The exit frame then overtakes "late", which arrives after it and
// is lost, every run.
func TestExecWaitsForABackgroundProcessThatHoldsTheOutput(t *testing.T) {
	s := startExecSession(t, ListenerConfig{})
	s.request([]string{"sh", "-c", "echo started; (sleep 2; echo late) & exit 0"})
	stdout, stderr, code := s.answer()
	if code != 0 || string(stdout) != "started\nlate\n" || len(stderr) != 0 {
		t.Fatalf("got code %d, stdout %q, stderr %q; want 0 and the background process's line before the exit", code, stdout, stderr)
	}
	if err := s.servedErr(); err != nil {
		t.Fatalf("a command that ended on its own is not a handler failure: %v", err)
	}
}

// waitHeartbeat waits until the heartbeat file is clearly ticking (ticking)
// or clearly stopped (!ticking).
func waitHeartbeat(t *testing.T, hb string, ticking bool) {
	t.Helper()
	last := heartbeatSize(t, hb)
	grew, still := 0, 0
	deadline := time.Now().Add(execTestBudget)
	for time.Now().Before(deadline) {
		time.Sleep(120 * time.Millisecond)
		now := heartbeatSize(t, hb)
		if now > last {
			grew++
			still = 0
		} else {
			still++
			grew = 0
		}
		last = now
		// The helper writes every 50 ms, so two samples 120 ms apart that
		// both grew are a process that is going; six that did not are one
		// that is not. Six rather than two: a loaded runner can stall a
		// live process briefly, and "stopped" must not be read into that.
		if ticking && grew >= 2 {
			return
		}
		if !ticking && still >= 6 {
			return
		}
	}
	if ticking {
		t.Fatalf("the background process never started writing %s", hb)
	}
	t.Fatalf("the background process is still writing %s", hb)
}

// waitProcessGone waits until pid is no longer running. A killed orphan may
// sit as a zombie for a moment, until its new parent reaps it.
func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(execTestBudget)
	for time.Now().Before(deadline) {
		if !processIsRunning(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("process %d is still running", pid)
}

func heartbeatSize(t *testing.T, hb string) int64 {
	t.Helper()
	fi, err := os.Stat(hb)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// processIsRunning reports whether pid names a live process. A zombie is
// not running: it is dead and only waiting to be reaped.
func processIsRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
		return false
	}
	// Linux: the state is the third field of /proc/<pid>/stat, after the
	// command name in parentheses (the name may hold spaces).
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if i := strings.LastIndexByte(string(b), ')'); i >= 0 {
			if fields := strings.Fields(string(b[i+1:])); len(fields) > 0 && fields[0] == "Z" {
				return false
			}
		}
	}
	return true
}
