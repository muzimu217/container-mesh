// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Regression for deploy/anchor/install.sh — the LOCAL half of the anchor
// rebuild (compile → ship → run → read the evidence back).
//
// ★ WHY THIS FILE EXISTS.
//
//	install.sh talks to a machine that is not this one: it copies files
//	there with scp and runs a payload there with ssh. Everything that
//	crosses that boundary is a place where a LOCAL convention can quietly
//	mean something ELSE on the other side — and the failure is invisible
//	here, because the local script exits 0.
//
//	The bug found on the real host is exactly that shape, and it is the
//	same shape as the defect the hub's installer hit (a remote heredoc
//	calling a shell function that only exists locally):
//
//	  install.sh built the remote command like this
//
//	      bash /tmp/cmesh-anchor-install/host.sh \
//	          CMESH_BIN_SRC=/tmp/cmesh-anchor-install/cmesh.install ...
//
//	  Those are POSITIONAL ARGUMENTS to host.sh, not ENVIRONMENT
//	  VARIABLES. `bash script VAR=value` does not export anything — the
//	  variables stay unset inside the payload, the payload says "no source
//	  binary given: keeping the installed one" and installs nothing, while
//	  the local script reports success.
//
//	So the assertions here are about WHAT CROSSES THE BOUNDARY, not about
//	what the payload does with it:
//	  * the payload receives its configuration in the ENVIRONMENT;
//	  * the staging directory exists before the first file is copied into
//	    it (on a reinstalled host /tmp/... does not exist, so the very
//	    first scp fails and the whole rebuild dies on step one);
//	  * the evidence read-back FAILS when the unit does not come up, so a
//	    rebuild cannot report success with a dead anchor behind it;
//	  * the cleanup does not use a recursive delete.
//
//	The remote side is a FAKE: `ssh` and `scp` are stubbed by shell
//	scripts in a temporary directory, so the test needs no network, no
//	root and no second machine — and it records ONE ORDERED LOG, so the
//	ORDER of the remote choreography is asserted too.
package anchor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHost stands in for the reinstalled machine.
//
// Root is the sandbox that plays the role of the remote filesystem, Stub
// is a directory of stub commands (`systemctl`, `cmesh`) that are first on
// PATH, and Log records every remote call in the order it was made.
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

	// The fake ssh: the LAST argument is the remote command. It is run
	// here, locally, so the assertion can be made on what the payload
	// actually SAW.
	writeStub(t, filepath.Join(stub, "ssh"), sshStub)
	// The fake scp: the last two non-option arguments are the source and
	// the "user@host:path" destination.
	writeStub(t, filepath.Join(stub, "scp"), scpStub)
	// The stub systemctl: it records every call and can be told to
	// report the unit as inactive.
	writeStub(t, filepath.Join(stub, "systemctl"), systemctlStub)
	// The stub cmesh: `cmesh version` is what the evidence read-back asks
	// for.
	writeStub(t, filepath.Join(stub, "cmesh"), cmeshStub)
	return h
}

func writeStub(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", path, err)
	}
}

// sshStub runs the remote command locally and records it.
//
// The exit code of the command is the exit code of the "ssh", so a remote
// step that fails fails the local script — exactly like a real ssh.
const sshStub = `#!/bin/sh
cmd=""
for a in "$@"; do cmd="$a"; done
printf 'ssh: %s\n' "$cmd" >> "$CMESH_FAKE_LOG"
exec /bin/sh -c "$cmd"
`

// scpStub copies into the sandbox and records the copy.
//
// The payload script is replaced by a STUB that reports what it saw: the
// environment it was given, and the positional arguments it was given.
// Those are two different things, and the difference is the whole point.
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
case "$(basename "$path")" in
host.sh)
	cat >"$path" <<'STUBEOF'
#!/bin/sh
echo "PAYLOAD-ARGC=$#"
for a in "$@"; do echo "PAYLOAD-ARG=$a"; done
for v in CMESH_BIN_SRC CMESH_UNIT_SRC CMESH_DISCOVERY_ENV_SOURCE CMESH_SKIP_IDENTITY; do
	val=$(printenv "$v" 2>/dev/null || true)
	echo "PAYLOAD-ENV $v=$val"
done
STUBEOF
	chmod 0755 "$path"
	;;
*)
	cp "$src" "$path"
	;;
esac
`

// systemctlStub records every call. The mode file in the sandbox decides
// whether the unit reports itself as active.
const systemctlStub = `#!/bin/sh
printf 'systemctl: %s\n' "$*" >> "$CMESH_FAKE_LOG"
mode=$(cat "$(dirname "$0")/../systemd-mode" 2>/dev/null || echo active)
case "$1" in
is-active)
	if [ "$mode" = inactive ]; then
		echo inactive
		exit 3
	fi
	echo active
	exit 0
	;;
is-enabled)
	if [ "$mode" = disabled ]; then
		echo disabled
		exit 1
	fi
	echo enabled
	exit 0
	;;
esac
exit 0
`

const cmeshStub = `#!/bin/sh
case "$1" in
version) echo "cmesh fake-version" ;;
*) exit 0 ;;
esac
`

// run runs install.sh against the fake host.
//
// stage is the directory the installer stages into on the "remote"; it is
// inside the sandbox, so everything the installer writes lands there.
func (h *fakeHost) run(t *testing.T, stage, systemdMode string) (string, int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.Root, "systemd-mode"), []byte(systemdMode+"\n"), 0o644); err != nil {
		t.Fatalf("write systemd mode: %v", err)
	}
	script, err := filepath.Abs("install.sh")
	if err != nil {
		t.Fatalf("abs install.sh: %v", err)
	}
	cmd := exec.Command("bash", script, "root@test.invalid")
	cmd.Dir = filepath.Dir(script)
	cmd.Env = append(os.Environ(),
		"PATH="+h.Stub+string(os.PathListSeparator)+os.Getenv("PATH"),
		"CMESH_FAKE_LOG="+h.Log,
		"CMESH_VERSION=fake-version",
		// The staging directory lives INSIDE the sandbox, so every
		// write the installer makes lands there and the real /tmp is
		// never touched.
		"CMESH_STAGE="+stage,
		// The evidence is read from the INSTALLED path, so that path
		// has to point at the stub inside the sandbox — the real
		// /usr/local/bin/cmesh does not exist here, and reading it
		// would be reading some other machine's binary.
		"CMESH_BIN_PATH="+filepath.Join(h.Stub, "cmesh"),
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

// ★ THE PAYLOAD MUST GET ITS CONFIGURATION IN THE ENVIRONMENT.
//
// The remote command used to be
//
//	bash /tmp/.../host.sh CMESH_BIN_SRC=/tmp/... CMESH_UNIT_SRC=/tmp/...
//
// which passes them as POSITIONAL ARGUMENTS. host.sh reads them from the
// ENVIRONMENT, so inside the payload they were UNSET: the binary was not
// installed, the unit was not installed, and the local script exited 0
// saying it had done both.
//
// The stub payload prints its argument count and the value of each
// variable, so the assertion is on what the payload ACTUALLY SAW — not on
// a line the local script printed.
func TestInstallScriptHandsThePayloadItsConfigurationThroughTheEnvironment(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, filepath.Join(h.Root, "stage"), "active")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc != 0 {
		t.Fatalf("install.sh exited %d, want 0", rc)
	}

	if !strings.Contains(out, "PAYLOAD-ARGC=0") {
		t.Errorf("the payload received positional arguments; its configuration is not in the environment:\n%s", out)
	}
	for _, want := range []string{
		"PAYLOAD-ENV CMESH_BIN_SRC=",
		"PAYLOAD-ENV CMESH_UNIT_SRC=",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the payload did not see %q at all:\n%s", want, out)
		}
	}
	// The values must be the staged paths, not empty strings.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "PAYLOAD-ENV CMESH_BIN_SRC=") {
			got := strings.TrimPrefix(line, "PAYLOAD-ENV CMESH_BIN_SRC=")
			if got == "" {
				t.Errorf("the payload's CMESH_BIN_SRC was EMPTY:\n%s", out)
			}
			if !strings.HasSuffix(got, "/cmesh.install") {
				t.Errorf("CMESH_BIN_SRC=%q is not the staged binary", got)
			}
		}
		if strings.HasPrefix(line, "PAYLOAD-ENV CMESH_UNIT_SRC=") {
			got := strings.TrimPrefix(line, "PAYLOAD-ENV CMESH_UNIT_SRC=")
			if got == "" {
				t.Errorf("the payload's CMESH_UNIT_SRC was EMPTY:\n%s", out)
			}
			if !strings.HasSuffix(got, "/cmesh-serve-discovery.service") {
				t.Errorf("CMESH_UNIT_SRC=%q is not the staged unit", got)
			}
		}
	}
}

// ★ THE STAGING DIRECTORY MUST EXIST BEFORE THE FIRST FILE LANDS IN IT.
//
// The installer copied into /tmp/cmesh-anchor-install and only created
// that directory LATER, in the ssh that runs the payload. On a host that
// was reinstalled the directory does not exist, so the FIRST scp fails
// with "dest open ...: No such file or directory" and the rebuild dies
// before it does anything at all.
func TestInstallScriptCreatesTheStagingDirectoryBeforeItCopiesIntoIt(t *testing.T) {
	h := newFakeHost(t)
	stage := filepath.Join(h.Root, "stage")
	out, rc := h.run(t, stage, "active")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc != 0 {
		t.Fatalf("install.sh exited %d, want 0", rc)
	}

	calls := h.calls(t)
	firstSCP, firstMkdir := -1, -1
	for i, c := range calls {
		if firstSCP < 0 && strings.HasPrefix(c, "scp:") {
			firstSCP = i
		}
		if firstMkdir < 0 && strings.Contains(c, "mkdir -p") && strings.Contains(c, stage) {
			firstMkdir = i
		}
	}
	if firstSCP < 0 {
		t.Fatalf("no scp was made:\n%s", strings.Join(calls, "\n"))
	}
	if firstMkdir < 0 {
		t.Fatalf("the staging directory %s was never created:\n%s", stage, strings.Join(calls, "\n"))
	}
	if firstMkdir > firstSCP {
		t.Errorf("the staging directory was created AFTER the first scp (mkdir at %d, scp at %d):\n%s",
			firstMkdir, firstSCP, strings.Join(calls, "\n"))
	}
}

// ★ THE EVIDENCE MUST FAIL WHEN THE ANCHOR IS NOT UP.
//
// The read-back ran `systemctl status ... || true`, so the `|| true`
// swallowed the failure: a rebuild that left the anchor DEAD printed the
// "evidence" and exited 0. The evidence exists to be trusted — if it
// cannot prove the service is up, the rebuild has not succeeded.
func TestInstallScriptFailsWhenTheAnchorDoesNotComeUp(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, filepath.Join(h.Root, "stage"), "inactive")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	if rc == 0 {
		t.Errorf("install.sh exited 0 although the anchor is NOT active:\n%s", out)
	}
}

// ★ THE CLEANUP MUST NOT BE A RECURSIVE DELETE.
//
// The staging directory is the installer's own scratch space, but
// `rm -rf` on a path that comes from a variable is the shape of the
// Round 98 incident (a recursive delete whose path was resolved wrongly).
// The rebuild removes a fixed set of files it created, and the directory
// itself with `rmdir`, which refuses to remove a non-empty directory.
func TestInstallScriptDoesNotCleanUpWithARecursiveDelete(t *testing.T) {
	h := newFakeHost(t)
	out, rc := h.run(t, filepath.Join(h.Root, "stage"), "active")
	t.Logf("install.sh exit=%d\n%s", rc, out)
	for _, c := range h.calls(t) {
		if strings.Contains(c, "rm -rf") {
			t.Errorf("the cleanup uses a recursive delete: %q", c)
		}
	}
}
