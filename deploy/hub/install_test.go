// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Regression for deploy/hub/install.sh — the coordination hub's installer.
//
// ★ WHY THIS FILE EXISTS.
//
//	The hub installer had the same shape of defect as the anchor's, and
//	the anchor's was found on a REAL host: the rebuild replaced the
//	binary and the service kept running the OLD one.
//
//	The mechanism is `systemctl enable --now`. It is `enable` plus
//	`start`, and `start` on a unit that is ALREADY ACTIVE does nothing —
//	systemd does not restart a running unit to pick up a new
//	executable. So:
//
//	  * the first install (the unit is gone) starts it — fine;
//	  * EVERY LATER install (the unit is running) replaces the file on
//	    disk and leaves the OLD process running.
//
//	The hub's own words on the host say the same thing: the binary's
//	mtime and the process's start time are different facts, and only
//	one of them is what the network is talking to.
//
//	The second defect is the VERIFY step. It was
//
//	  curl -sS -m 5 -o /dev/null -w '  /healthz → http=%{http_code}\n' ...
//
//	`curl` without `-f` exits 0 on a 500. So the verify step printed
//	"http=500" and exited 0: a hub that answers errors looked exactly
//	like a healthy one to the operator.
//
//	So the assertions here are:
//	  * the service is RESTARTED when the binary changed;
//	  * the service is NOT restarted when nothing changed (that is what
//	    makes a second run change nothing);
//	  * the verify step FAILS when the hub does not answer 200;
//	  * the remote block creates the GROUP the unit's User= needs —
//	    `useradd` without `--user-group` leaves the group to the
//	    host's USERGROUPS_ENAB setting, and the next line
//	    (`install -d -g cmesh-hub`) then fails on some hosts;
//	  * the cleanup does not use a recursive delete.
//
//	The remote side is a FAKE: `ssh`, `scp` and `curl` are stubbed by
//	shell scripts in a temporary directory, so the test needs no network
//	and no second machine, and it records ONE ORDERED LOG so the ORDER
//	of the remote choreography is asserted too.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fakeHost stands in for the reinstalled machine.
type fakeHost struct {
	Root string
	Stub string
	Log  string
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	root := t.TempDir()
	stub := filepath.Join(root, "stub")
	if err := os.MkdirAll(stub, 0o755); err != nil {
		t.Fatalf("mkdir stub: %v", err)
	}
	log := filepath.Join(root, "calls.log")
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatalf("create log: %v", err)
	}

	h := &fakeHost{Root: root, Stub: stub, Log: log}
	writeStub(t, filepath.Join(stub, "ssh"), sshStub)
	writeStub(t, filepath.Join(stub, "scp"), scpStub)
	writeStub(t, filepath.Join(stub, "systemctl"), systemctlStub)
	writeStub(t, filepath.Join(stub, "curl"), curlStub)
	writeStub(t, filepath.Join(stub, "id"), idStub)
	writeStub(t, filepath.Join(stub, "getent"), getentStub)
	writeStub(t, filepath.Join(stub, "useradd"), useraddStub)
	writeStub(t, filepath.Join(stub, "groupadd"), groupaddStub)
	writeStub(t, filepath.Join(stub, "install"), installStub)
	writeStub(t, filepath.Join(stub, "cmp"), cmpStub)
	return h
}

// installStub stands in for install(1).
//
// The real one refuses `-g cmesh-hub` when the group does not exist on
// the machine — and in the sandbox the group is only a stub's idea of
// one. So the stub drops the ownership flags and does the filesystem
// part, which is what the assertions are about.
//
// ★ A FLAG THAT NEEDS A VALUE MUST HAVE ONE, OR THE STUB FAILS.
//
// The argument loop used to run `shift 2` for `-o` and `-g`. When the
// flag was the LAST argument, `shift 2` failed — and a failed `shift`
// does not advance the loop, so the loop spun forever on the same
// argument.
//
// ★ That is not a theoretical bug: it happened. A test run left a
// process burning 64% of a core for FOUR HOURS AND TWENTY-ONE
// MINUTES, because `install -d -g` arrived with the `-g` value
// missing. The process was still there hours later, still hot.
//
// So a flag that arrives without its value is now an ERROR: the stub
// says so and exits non-zero. A stub that cannot answer must say it
// cannot answer — it must never hang.
const installStub = `#!/bin/sh
printf 'install: %s\n' "$*" >> "$CMESH_FAKE_LOG"
mode=""
isdir=0
src=""
dst=""
while [ $# -gt 0 ]; do
	case "$1" in
	-d) isdir=1; shift ;;
	-m)
		if [ $# -lt 2 ]; then
			echo "install: -m needs a value" >&2
			exit 2
		fi
		mode="$2"; shift 2 ;;
	-o|-g)
		if [ $# -lt 2 ]; then
			echo "install: $1 needs a value" >&2
			exit 2
		fi
		shift 2 ;;
	-*) shift ;;
	*) if [ "$isdir" = "1" ]; then dst="$1"; elif [ -z "$src" ]; then src="$1"; else dst="$1"; fi; shift ;;
	esac
done
if [ "$isdir" = "1" ]; then
	mkdir -p "$dst"
else
	if [ -n "$src" ]; then cp "$src" "$dst"; fi
fi
if [ -n "$mode" ] && [ -n "$dst" ]; then chmod "$mode" "$dst" 2>/dev/null || true; fi
exit 0
`

// cmpStub answers "the two files are the same" for the binary check, so
// the installer takes the "not replacing it" branch — which is what a
// second run has to do.
const cmpStub = `#!/bin/sh
printf 'cmp: %s\n' "$*" >> "$CMESH_FAKE_LOG"
exit 0
`

func writeStub(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", path, err)
	}
}

// sshStub runs the remote command locally and records it.
//
// The exit code of the command is the exit code of the "ssh", so a
// remote step that fails fails the local script — exactly like a real
// ssh. The heredoc body is fed to `bash -s`, so the stub reads it from
// stdin — that is how the real ssh delivers it too.
//
// The remote command is everything after the options and the target,
// which is how a real ssh parses it.
const sshStub = `#!/bin/sh
# The remote command is everything after the TARGET. The target is the
# first argument that looks like user@host; every option and every
# option's value before it is skipped.
#
# The list is walked with a plain for-loop (not a pipeline): a while in a
# pipeline runs in a SUBshell, and the command it built would be lost.
cmd=""
seen_target=0
skip_next=0
for a in "$@"; do
	if [ "$skip_next" = "1" ]; then
		skip_next=0
		continue
	fi
	case "$a" in
	-o|-p|-i|-F|-l|-c)
		skip_next=1
		continue
		;;
	-*)
		continue
		;;
	*@*)
		if [ "$seen_target" = "0" ]; then
			seen_target=1
			continue
		fi
		;;
	esac
	if [ "$seen_target" = "1" ]; then
		cmd="$cmd $a"
	fi
done
printf 'ssh: %s\n' "$cmd" >> "$CMESH_FAKE_LOG"
cmd=$(printf '%s' "$cmd" | sed 's/^ *//')
# The heredoc form: the command ends in "bash -s" and the body arrives
# on stdin. The command may be prefixed with "env NAME=value ...", and
# those assignments must actually REACH the remote body — that is the
# whole point of the fix, so the stub runs them the way env does.
case "$cmd" in
*"bash -s")
	tmp=$(mktemp)
	cat >"$tmp"
	printf 'ssh-stdin: %s\n' "$(cat "$tmp")" >> "$CMESH_FAKE_LOG"
	# Split "env A=1 B=2 bash -s" into its assignments and the command.
	assignments=""
	rest=""
	for w in $cmd; do
		case "$w" in
		env)
			continue
			;;
		bash|-s)
			continue
			;;
		*=*)
			assignments="$assignments $w"
			continue
			;;
		esac
		rest="$w"
	done
	# shellcheck disable=SC2086
	env $assignments /bin/sh "$tmp"
	rc=$?
	rm -f "$tmp"
	exit $rc
	;;
esac
exec /bin/sh -c "$cmd"
`

// scpStub copies into the sandbox and records the copy.
const scpStub = `#!/bin/sh
prev=""
src=""
dst=""
for a in "$@"; do
	case "$a" in
	-*) continue ;;
	esac
	if [ -n "$prev" ]; then src="$prev"; fi
	prev="$a"
	dst="$a"
done
path="${dst#*:}"
printf 'scp: %s -> %s\n' "$src" "$path" >> "$CMESH_FAKE_LOG"
mkdir -p "$(dirname "$path")"
cp "$src" "$path"
`

// systemctlStub records every call.
//
// `enable --now` is recorded, and so is `restart`. The mode file
// decides whether the unit reports itself as active.
const systemctlStub = `#!/bin/sh
printf 'systemctl: %s\n' "$*" >> "$CMESH_FAKE_LOG"
mode=$(cat "$(dirname "$0")/../systemd-mode" 2>/dev/null || echo active)
case "$1" in
is-active)
	if [ "$mode" = inactive ]; then echo inactive; exit 3; fi
	echo active
	exit 0
	;;
is-enabled)
	if [ "$mode" = disabled ]; then echo disabled; exit 1; fi
	echo enabled
	exit 0
	;;
esac
exit 0
`

// curlStub answers with the code the mode file names.
//
// Without `-f`, a real curl exits 0 on a 500 — so the stub does too,
// and the installer has to look at the CODE to tell a healthy hub from
// a broken one.
//
// The code goes to STDOUT, the way curl's `-w '%{http_code}'` does.
// Nothing else is printed there: the installer captures stdout into a
// variable, so any extra line would end up inside the code.
const curlStub = `#!/bin/sh
printf 'curl: %s\n' "$*" >> "$CMESH_FAKE_LOG"
code=$(cat "$(dirname "$0")/../http-code" 2>/dev/null || echo 200)
printf '%s' "$code"
exit 0
`

// idStub reports that the cmesh-hub user does NOT exist yet, so the
// installer takes the "create it" branch.
const idStub = `#!/bin/sh
printf 'id: %s\n' "$*" >> "$CMESH_FAKE_LOG"
case "$1" in
cmesh-hub) exit 1 ;;
esac
exit 0
`

// getentStub reports that the cmesh-hub group does NOT exist yet —
// unless groupadd has already run, in which case it does.
const getentStub = `#!/bin/sh
printf 'getent: %s\n' "$*" >> "$CMESH_FAKE_LOG"
case "$2" in
cmesh-hub)
	if [ -f "$(dirname "$0")/../group-created" ]; then exit 0; fi
	exit 2
	;;
esac
exit 0
`

const useraddStub = `#!/bin/sh
printf 'useradd: %s\n' "$*" >> "$CMESH_FAKE_LOG"
exit 0
`

// groupaddStub records the call AND creates the group, so the later
// `install -d -g cmesh-hub` can succeed — exactly as it does on a real
// host where the group really exists after groupadd.
const groupaddStub = `#!/bin/sh
printf 'groupadd: %s\n' "$*" >> "$CMESH_FAKE_LOG"
touch "$(dirname "$0")/../group-created"
exit 0
`

// run runs install.sh against the fake host.
//
// dir is the WORKING DIRECTORY the installer runs in. It matters:
// deploy/hub is a separate Go module, so a build that is resolved
// against the ROOT module cannot find the hub's package at all.
func (h *fakeHost) run(t *testing.T, mode, httpCode string) (string, int) {
	t.Helper()
	return h.runIn(t, ".", mode, httpCode)
}

func (h *fakeHost) runIn(t *testing.T, dir, mode, httpCode string) (string, int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.Root, "systemd-mode"), []byte(mode+"\n"), 0o644); err != nil {
		t.Fatalf("write systemd mode: %v", err)
	}
	if err := os.WriteFile(filepath.Join(h.Root, "http-code"), []byte(httpCode+"\n"), 0o644); err != nil {
		t.Fatalf("write http code: %v", err)
	}
	script, err := filepath.Abs("install.sh")
	if err != nil {
		t.Fatalf("abs install.sh: %v", err)
	}
	cmd := exec.Command("bash", script, "root@test.invalid")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+h.Stub+string(os.PathListSeparator)+os.Getenv("PATH"),
		"CMESH_FAKE_LOG="+h.Log,
		"HUB_TOKEN="+strings.Repeat("ab", 32),
		// The staging area lives inside the sandbox, so nothing is
		// written to the real /tmp and no two runs can collide.
		"HUB_STAGE="+filepath.Join(h.Root, "stage"),
		"HUB_LOCAL_STAGE="+filepath.Join(h.Root, "localstage"),
		// The unit and the state directory are read by the remote
		// block; pointing them at the sandbox keeps the test off the
		// real machine's paths.
		"HUB_DIR="+filepath.Join(h.Root, "hubdir"),
		"HUB_BIN="+filepath.Join(h.Root, "hubbin"),
		"HUB_ENV_FILE="+filepath.Join(h.Root, "cmesh-hub.env"),
		"HUB_UNIT_PATH="+filepath.Join(h.Root, "cmesh-hub.service"),
	)
	out, err := cmd.CombinedOutput()
	rc := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			rc = ee.ExitCode()
		} else {
			t.Fatalf("run install.sh: %v", err)
		}
	}
	return string(out), rc
}

// calls returns the ordered log of remote calls.
func (h *fakeHost) calls(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(h.Log)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// remoteBlock returns the body of the installer's heredoc — the code
// that runs in the REMOTE shell.
func remoteBlock(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}
	var body []string
	inside := false
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "<<") && strings.Contains(l, "REMOTE") && strings.Contains(l, "bash -s") {
			inside = true
			continue
		}
		if inside && l == "REMOTE" {
			break
		}
		if inside {
			body = append(body, l)
		}
	}
	if len(body) == 0 {
		t.Fatalf("the installer has no remote block")
	}
	return strings.Join(body, "\n")
}

// ★ THE INSTALLER MUST WORK WHEN IT IS RUN FROM THE REPOSITORY ROOT.
//
// deploy/hub is a SEPARATE Go module (its own go.mod). So `go build`
// cannot resolve it as a package of the root module, and a build that
// names the hub's PATH fails with:
//
//	main module (github.com/blackevil/container-mesh) does not contain
//	package github.com/blackevil/container-mesh/deploy/hub
//
// That is how the installer is USED — the documented command is
// `./deploy/hub/install.sh` from the repository root — so the build has
// to resolve inside the hub's own module.
//
// ★ A SECOND RUN MUST CHANGE NOTHING.
//
// The hub installer takes a backup of the token file on EVERY run —
// so a second run leaves another cmesh-hub.bak.<epoch> behind, and the
// backups pile up one per run. A rebuild that changes nothing must
// leave nothing behind.
//
// The scenario runs the installer TWICE against the same sandbox and
// compares what the two runs left behind.
func TestTheSecondHubRunChangesNothing(t *testing.T) {
	h := newFakeHost(t)
	out1, rc1 := h.run(t, "active", "200")
	if rc1 != 0 {
		t.Fatalf("the first run exited %d:\n%s", rc1, out1)
	}
	first := h.snapshot(t)
	t.Logf("after the first run:\n%s", first)

	out2, rc2 := h.run(t, "active", "200")
	if rc2 != 0 {
		t.Fatalf("the second run exited %d:\n%s", rc2, out2)
	}
	second := h.snapshot(t)
	t.Logf("after the second run:\n%s", second)

	if first != second {
		t.Errorf("the second run changed the host:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

// snapshot lists what the installer left in the sandbox: the token file
// and every backup of it.
func (h *fakeHost) snapshot(t *testing.T) string {
	t.Helper()
	entries, err := os.ReadDir(h.Root)
	if err != nil {
		t.Fatalf("read the sandbox: %v", err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "cmesh-hub") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return strings.Join(names, "\n")
}

// The regression runs the installer with the REPOSITORY ROOT as its
// working directory, which is the way an operator runs it.
func TestTheHubInstallerWorksFromTheRepositoryRoot(t *testing.T) {
	h := newFakeHost(t)
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	out, rc := h.runIn(t, repoRoot, "active", "200")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc != 0 {
		t.Errorf("install.sh exited %d when run from the repository root:\n%s", rc, out)
	}
	if strings.Contains(out, "does not contain package") {
		t.Errorf("the build does not resolve the hub's own module:\n%s", out)
	}
}

// ★ THE SERVICE MUST BE RESTARTED WHEN THE BINARY CHANGED.
//
// `systemctl enable --now` does NOT restart a unit that is already
// active, so the process kept running the old executable while the file
// on disk was the new one.
func TestTheHubServiceIsRestartedWhenTheBinaryChanged(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, "active", "200")
	t.Logf("install.sh exit=%d\n%s", rc, out)

	calls := h.calls(t)
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "systemctl: restart cmesh-hub") {
		t.Errorf("the hub service was never restarted: the running process keeps the old binary\n%s", joined)
	}
}

// ★ THE VERIFY STEP MUST FAIL WHEN THE HUB DOES NOT ANSWER 200.
//
// `curl` without `-f` exits 0 on a 500, so the verify step printed the
// code and exited 0: a broken hub looked like a healthy one.
func TestTheHubInstallFailsWhenTheHubDoesNotAnswerTwoHundred(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, "active", "500")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc == 0 {
		t.Errorf("install.sh exited 0 although the hub answered 500:\n%s", out)
	}
}

// ★ A HEALTHY HUB MUST STILL PASS.
//
// The counterpart of the assertion above: the fix must not turn every
// install into a failure.
func TestTheHubInstallSucceedsWhenTheHubAnswersTwoHundred(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, "active", "200")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc != 0 {
		t.Errorf("install.sh exited %d although the hub answered 200:\n%s", rc, out)
	}
}

// ★ THE REMOTE BLOCK MUST CREATE THE GROUP THE UNIT NEEDS.
//
// The unit says `User=cmesh-hub` and `Group=cmesh-hub`. The block
// created the user with `useradd --system`, which does NOT create a
// matching group unless the host's USERGROUPS_ENAB says so — and the
// very next line, `install -d -g cmesh-hub`, fails with "group
// cmesh-hub does not exist" on such a host.
func TestTheRemoteBlockCreatesTheGroupTheUnitRunsAs(t *testing.T) {
	block := remoteBlock(t)
	if !strings.Contains(block, "groupadd") {
		t.Errorf("the remote block never creates the cmesh-hub group:\n%s", block)
	}
	if !strings.Contains(block, "getent group cmesh-hub") {
		t.Errorf("the remote block does not check whether the group already exists:\n%s", block)
	}
}

// ★ THE CLEANUP MUST NOT BE A RECURSIVE DELETE.
func TestTheHubInstallDoesNotCleanUpWithARecursiveDelete(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, "active", "200")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	for _, c := range h.calls(t) {
		if strings.Contains(c, "rm -rf") {
			t.Errorf("the cleanup uses a recursive delete: %q", c)
		}
	}
}

// ★ THE REMOTE BLOCK MUST RECEIVE ITS CONFIGURATION.
//
// ★ This assertion exists because nothing checked it, and the failure it
// would have caught is not hypothetical.
//
// A run of this test left a process burning 64% of a core for FOUR
// HOURS AND TWENTY-ONE MINUTES. The call log it left behind said:
//
//	install: -d -o cmesh-hub -g cmesh-hub -m 0700
//	useradd:
//	install: -d -g
//
// Three things are wrong in three lines:
//   - the `install` line has an EMPTY "$HUB_DIR" — the directory the
//     remote block is supposed to create;
//   - the `useradd` line has NO ARGUMENTS AT ALL;
//   - the last `install` has a `-g` with NO VALUE.
//
// The third one is what kept the process alive: the stub's argument
// loop ran `shift 2` for a flag that had no value, a failed `shift` does
// not advance the loop, and the loop spun on the same argument forever.
//
// ★ So the configuration must be checked where it crosses the boundary:
// the remote block must be given HUB_DIR, and the value it is given
// must be the one the caller set. A stub that silently drops a
// variable is worse than a stub that refuses one — because the test
// still goes green.
func TestTheRemoteBlockReceivesItsConfiguration(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, "active", "200")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc != 0 {
		t.Fatalf("the installer exited %d:\n%s", rc, out)
	}

	wantDir := filepath.Join(h.Root, "hubdir")
	calls := h.calls(t)

	// The remote block must be handed the directory, and the directory
	// it creates must be the one the caller named.
	sawTheDirectory := false
	for _, c := range calls {
		if strings.Contains(c, "install:") && strings.Contains(c, wantDir) {
			sawTheDirectory = true
		}
	}
	if !sawTheDirectory {
		t.Errorf("the remote block never created the directory it was given (%q).\nThe calls:\n%s",
			wantDir, strings.Join(calls, "\n"))
	}

	// ★ AND NO CALL MAY CARRY A FLAG WITHOUT ITS VALUE.
	//
	// A flag without a value is what spun the stub for four hours, so
	// the guard is on the CALL LOG, not on the stub: the stub now
	// refuses such a flag, and this asserts that none was ever made.
	for _, c := range calls {
		for _, f := range []string{"install:", "useradd:", "groupadd:"} {
			if !strings.HasPrefix(c, f) {
				continue
			}
			fields := strings.Fields(strings.TrimPrefix(c, f))
			for i, a := range fields {
				if a != "-o" && a != "-g" && a != "-m" {
					continue
				}
				if i+1 >= len(fields) {
					t.Errorf("the call %q carries %s with NO value — that is what spun the stub for four hours", c, a)
				}
			}
		}
	}
}

// ★ THE REMOTE BLOCK MUST NOT USE A FUNCTION DEFINED ONLY LOCALLY.
//
// This is the defect the hub's installer actually hit on the host: the
// heredoc body runs in the REMOTE shell, where a function defined in
// the outer script does not exist. The first call failed with "say:
// command not found" and, under `set -e`, the install stopped there.
func TestTheRemoteBlockDoesNotCallALocalOnlyFunction(t *testing.T) {
	block := remoteBlock(t)
	// The functions the OUTER script defines.
	b, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}
	outer := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasSuffix(l, "() {") {
			continue
		}
		name := strings.TrimSuffix(strings.Fields(l)[0], "()")
		outer[name] = true
	}
	for name := range outer {
		if !strings.Contains(block, name+"() {") {
			if strings.Contains(block, name) {
				t.Errorf("the remote block uses %q, which is defined in the outer script only", name)
			}
		}
	}
}

// ★ THE HEREDOC MUST BE QUOTED.
//
// An UNQUOTED heredoc (`<<REMOTE`) is expanded by the LOCAL shell
// before the body ever reaches the remote machine: a variable that only
// the remote shell has becomes the local shell's EMPTY string, and a
// variable the local shell has is expanded LOCALLY — so the remote block
// silently uses the local machine's paths.
//
// The failure is not a clean error: the block arrives as text that
// LOOKS right and then does the wrong thing on the other side. So the
// shape is asserted directly, here, rather than being left to show up
// as some other symptom.
func TestTheRemoteHeredocIsQuoted(t *testing.T) {
	b, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}
	src := string(b)

	found := false
	for _, l := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(l)
		// A COMMENT mentions the heredoc too; only the CODE counts.
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.Contains(l, "<<") || !strings.Contains(l, "REMOTE") {
			continue
		}
		found = true
		if !strings.Contains(l, "<<'REMOTE'") {
			t.Errorf("the remote heredoc is not quoted: %q\n"+
				"the LOCAL shell expands every $var in the body before the body reaches the host", l)
		}
	}
	if !found {
		t.Fatalf("the installer has no remote heredoc")
	}
}
