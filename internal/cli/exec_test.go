// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// `cmesh exec` end to end, with the real binary: a real anchor process, real
// member processes, and the real one-shot command — each one a process of its
// own, so what these tests read is what an operator reads: stdout, stderr and
// the process's exit code.
//
// The tests that end in a refusal are the three places --no-exec has to hold
// (the join's listener, the anchor's listener, the relayed session a member
// serves through a trunk). Each sits next to its control — the same shape
// without the flag — so a refusal can never be read into "exec does not work
// here".

import (
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// execNet is a real anchor and the credential its members join with.
type execNet struct {
	dir  string
	addr string
	base string
	dev  identity.DeviceID
	proc *m4Member
	cred string
}

// startExecNet starts a real serve-discovery process with extra flags, waits
// until it answers, and issues a credential.
func startExecNet(t *testing.T, serveExtra ...string) *execNet {
	t.Helper()
	dir := t.TempDir()
	env := m4PrivateEnv()
	m4Run(t, env, "init", "--state", dir, "--passphrase", m4Pass)
	m4Run(t, env, "account", "create", "--state", dir, "--passphrase", m4Pass)
	m4Run(t, env, "account", "device-add", "--state", dir,
		"--device-passphrase", m4Pass, "--account-passphrase", m4Pass)
	shown := m4Run(t, env, "account", "show", "--state", dir,
		"--account-passphrase", m4Pass)
	accountPub := ""
	for _, line := range strings.Split(shown.Stdout, "\n") {
		if strings.HasPrefix(line, "pubkey.hex ") {
			accountPub = strings.TrimSpace(strings.TrimPrefix(line, "pubkey.hex "))
		}
	}
	if accountPub == "" {
		t.Fatalf("the anchor's account show printed no pubkey.hex line:\n%s", shown.Stdout)
	}
	addr := m4FreePort(t)
	proc := m4StartMember(t, dir, append([]string{"serve-discovery", "--state", dir,
		"--device-passphrase", m4Pass, "--addr", addr, "--announce", addr,
		"--account-pub", accountPub}, serveExtra...)...)
	n := &execNet{dir: dir, addr: addr, base: "http://" + addr, proc: proc}
	m4WaitFor(t, "the anchor answered /healthz", 30*time.Second, func() bool {
		resp, err := http.Get(n.base + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true
	})
	n.dev = m4LoadDevice(t, dir, m4Pass)
	n.cred, _ = chainMakeCredential(t, &m4Anchor{dir: dir, pass: m4Pass, disc: addr}, 5, time.Hour)
	return n
}

// execCommander joins one member that will run the command, and exits its
// join at once: a one-shot command's state directory is all a caller needs.
func (n *execNet) execCommander(t *testing.T) string {
	t.Helper()
	_, dir, _ := chainCredJoin(t, true, n.cred)
	return dir
}

// execDialer joins one member that will be asked to run something, resident,
// with extra join flags. It returns the member's process and device.
func (n *execNet) execDialer(t *testing.T, extra ...string) (*m4Member, identity.DeviceID) {
	t.Helper()
	join, _, dev := chainCredJoin(t, false, n.cred, extra...)
	return join, dev
}

// execFrom runs the real `cmesh exec` from one member's state directory.
func execFrom(t *testing.T, flags []string, fromDir string, target identity.DeviceID, argv ...string) m4Result {
	t.Helper()
	args := []string{"exec"}
	args = append(args, flags...)
	args = append(args, "--state", fromDir, "--device-passphrase", m4Pass, target.String(), "--")
	return m4Run(t, m4PrivateEnv(), append(args, argv...)...)
}

// execUntil runs the command until it exits with wantCode, or the budget runs
// out. A member that just joined is not in the caller's verified view yet,
// so the first attempts are allowed to miss; the LAST attempt's output is
// what a failure prints.
func execUntil(t *testing.T, what string, flags []string, fromDir string, target identity.DeviceID, wantCode int, argv ...string) m4Result {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var last m4Result
	for {
		last = execFrom(t, flags, fromDir, target, argv...)
		if last.ExitCode == wantCode {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the command never exited %d within 90s.\nlast exit: %d\nstdout:\n%s\nstderr:\n%s",
				what, wantCode, last.ExitCode, last.Stdout, last.Stderr)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// TestExecRunsOnAMemberAndGivesBackItsExitCode: the whole product, command
// line to process. The program here is cmesh itself — it exists wherever the
// test runs, and its output is known.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In cli.go, drop `case "exec"` from Run: the command is "unknown
// subcommand", exit 2.
func TestExecRunsOnAMemberAndGivesBackItsExitCode(t *testing.T) {
	n := startExecNet(t)
	member, memberDev := n.execDialer(t, "--listen", "127.0.0.1:0")
	commander := n.execCommander(t)
	bin := m4Binary(t)

	// The command, with an argument that looks like something private.
	got := execUntil(t, "the member ran the command", nil, commander, memberDev, 0,
		bin, "version", "hunter2-not-for-the-log")
	if want := "cmesh " + Version + "\n"; got.Stdout != want {
		t.Fatalf("stdout = %q, want %q (stderr %q)", got.Stdout, want, got.Stderr)
	}

	// The program's own exit code is the command's: `cmesh exec` with no
	// arguments is a usage error there too.
	got = execFrom(t, nil, commander, memberDev, bin, "exec")
	if got.ExitCode != 2 || !strings.Contains(got.Stderr, "usage: cmesh exec") {
		t.Fatalf("a program that exits 2 gave exit %d and stderr %q", got.ExitCode, got.Stderr)
	}
	// A program that is not there is 127, the shell's number.
	got = execFrom(t, nil, commander, memberDev, "cmesh-no-such-program-0000")
	if got.ExitCode != 127 || len(got.Stdout) != 0 {
		t.Fatalf("a missing program gave exit %d, stdout %q, stderr %q; want 127 and nothing on stdout",
			got.ExitCode, got.Stdout, got.Stderr)
	}

	// The member keeps its own record of who ran what: the program and how
	// many arguments — never the arguments, which is where passwords travel.
	// (The first command's notice: the two words after the program are
	// "version" and the private-looking one.)
	notice := ""
	m4WaitFor(t, "the member printed its exec notice", 10*time.Second, func() bool {
		for _, line := range strings.Split(member.stderr.String(), "\n") {
			if strings.Contains(line, "⚡ from ") {
				notice = line
				return true
			}
		}
		return false
	})
	if !strings.Contains(notice, "running ") || !strings.Contains(notice, "2 argument(s)") {
		t.Fatalf("the member's notice does not name the program and count the arguments: %q", notice)
	}
	if strings.Contains(member.stderr.String(), "hunter2-not-for-the-log") {
		t.Fatalf("the member's log carries a command argument:\n%s", member.stderr.String())
	}
}

// TestExecRunsOnTheAnchorUnlessItWasStartedWithNoExec: the default. An
// anchor accepts remote commands from its members, and --no-exec is what
// turns that off — while messages and files keep working.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In runServeDiscovery (discovery.go), pass `ExecDisabled: !*noExec`: the
// halves swap and both go red.
func TestExecRunsOnTheAnchorUnlessItWasStartedWithNoExec(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flag    string
		want    int
		refused bool
	}{
		{"default", "", 0, false},
		{"--no-exec", "--no-exec", 126, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var extra []string
			if tc.flag != "" {
				extra = append(extra, tc.flag)
			}
			n := startExecNet(t, extra...)
			commander := n.execCommander(t)
			got := execUntil(t, "the anchor answered the command", nil, commander, n.dev, tc.want, m4Binary(t), "version")
			if tc.refused {
				if len(got.Stdout) != 0 || !strings.Contains(got.Stderr, "--no-exec") {
					t.Fatalf("the refusal = exit %d, stdout %q, stderr %q; want 126, no stdout, and the flag on stderr",
						got.ExitCode, got.Stdout, got.Stderr)
				}
				return
			}
			if want := "cmesh " + Version + "\n"; got.Stdout != want {
				t.Fatalf("stdout = %q, want %q (stderr %q)", got.Stdout, want, got.Stderr)
			}
		})
	}
}

// TestExecIsRefusedByAMemberThatJoinedWithNoExec: the join's own listener.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In runJoin (discovery.go), drop `ExecDisabled: *noExec` from the listener
// config: a member joined with --no-exec still runs what it is sent.
func TestExecIsRefusedByAMemberThatJoinedWithNoExec(t *testing.T) {
	n := startExecNet(t)
	_, dev := n.execDialer(t, "--no-exec", "--listen", "127.0.0.1:0")
	commander := n.execCommander(t)
	got := execUntil(t, "the no-exec member answered", nil, commander, dev, 126, m4Binary(t), "version")
	if len(got.Stdout) != 0 || !strings.Contains(got.Stderr, "--no-exec") {
		t.Fatalf("the refusal = exit %d, stdout %q, stderr %q; want 126, no stdout, and the flag on stderr",
			got.ExitCode, got.Stdout, got.Stderr)
	}
}

// TestExecOverATrunk: a pure-outbound member — no listener, joined to the
// trunk — is a place a command can run. The control for the refusal below.
func TestExecOverATrunk(t *testing.T) {
	n := startExecNet(t, "--relay-trunk")
	_, dev := n.execDialer(t, "--relay-trunk", n.addr, "--relay-trunk-id", n.dev.String())
	commander := n.execCommander(t)
	got := execUntil(t, "the member answered through the trunk", nil, commander, dev, 0, m4Binary(t), "version")
	if want := "cmesh " + Version + "\n"; got.Stdout != want {
		t.Fatalf("stdout = %q, want %q (stderr %q)", got.Stdout, want, got.Stderr)
	}
}

// TestExecIsRefusedOverATrunkByANoExecMember: --no-exec reaches the relayed
// session too. The member has no listener, so the trunk is the ONLY way in,
// and the refusal can only have come from the config that path is served
// with.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In joinRelayTrunk (discovery.go), drop `ExecDisabled: execDisabled` from
// the ListenerConfig: a member joined with --no-exec AND --relay-trunk runs
// every command that arrives through the trunk.
func TestExecIsRefusedOverATrunkByANoExecMember(t *testing.T) {
	n := startExecNet(t, "--relay-trunk")
	_, dev := n.execDialer(t, "--no-exec", "--relay-trunk", n.addr, "--relay-trunk-id", n.dev.String())
	commander := n.execCommander(t)
	got := execUntil(t, "the no-exec member answered through the trunk", nil, commander, dev, 126, m4Binary(t), "version")
	if len(got.Stdout) != 0 || !strings.Contains(got.Stderr, "--no-exec") {
		t.Fatalf("the refusal = exit %d, stdout %q, stderr %q; want 126, no stdout, and the flag on stderr",
			got.ExitCode, got.Stdout, got.Stderr)
	}
}

// TestRemoteExecNoticeQuotesTheProgramName: the program is the caller's
// choice, and the notice ends up in the member's log. A name that carries a
// line break is still one line, and an argument never appears at all.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In remoteExecNotice (discovery.go), print the program with %s instead of
// %q: the forged line gets into the log.
func TestRemoteExecNoticeQuotesTheProgramName(t *testing.T) {
	out := captureStderrFor(t, func() {
		remoteExecNotice(identity.DeviceID("peer00000000000"), []string{"prog\n⚡ from somebody-else: running forged", "secret-argument"})
	})
	if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("one notice printed %d lines:\n%s", len(lines), out)
	}
	if !strings.Contains(out, `running "prog\n`) || !strings.Contains(out, "1 argument(s)") {
		t.Fatalf("the notice does not quote the program and count the arguments: %q", out)
	}
	if strings.Contains(out, "secret-argument") {
		t.Fatalf("an argument reached the log: %q", out)
	}
}

// TestExecTimeoutNamesTheBudget: when connecting does not happen inside
// --timeout, the command says so — and says that the command was not
// started.
func TestExecTimeoutNamesTheBudget(t *testing.T) {
	n := startExecNet(t)
	commander := n.execCommander(t)
	// The anchor goes away, so the caller's member view never arrives.
	if err := n.proc.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = n.proc.cmd.Wait()
	start := time.Now()
	got := execFrom(t, []string{"--timeout", "500ms"}, commander, n.dev, m4Binary(t), "version")
	if got.ExitCode != 1 || !strings.Contains(got.Stderr, "took longer than 500ms") {
		t.Fatalf("a connect budget that ran out gave exit %d and stderr %q", got.ExitCode, got.Stderr)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("the command waited %s for a 500ms budget", took)
	}
	if len(got.Stdout) != 0 {
		t.Fatalf("a command that never connected produced stdout: %q", got.Stdout)
	}
}

// TestExecTimeoutDoesNotCutACommandThatIsRunning: --timeout is for
// connecting. A command that runs longer than the budget still runs to its
// end.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In runExec, wrap the whole call in context.WithTimeout instead of the
// timer that stops at `connected`: the command is cut at the budget.
func TestExecTimeoutDoesNotCutACommandThatIsRunning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a shell one-liner")
	}
	n := startExecNet(t)
	_, dev := n.execDialer(t, "--listen", "127.0.0.1:0")
	commander := n.execCommander(t)
	// One second to connect, two seconds of command.
	flags := []string{"--timeout", "1s"}
	got := execUntil(t, "the member ran a command longer than the budget", flags, commander, dev, 0,
		"sh", "-c", "sleep 2; echo outlived")
	if got.Stdout != "outlived\n" {
		t.Fatalf("stdout = %q, stderr %q", got.Stdout, got.Stderr)
	}
}
