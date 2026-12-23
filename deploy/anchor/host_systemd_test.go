// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Regression for the SYSTEMD half of deploy/anchor/host.sh.
//
// ★ WHY THIS FILE EXISTS.
//
//	The payload's systemd step decides whether the anchor that is
//	REBUILDING is the anchor that is RUNNING. On the authorized host the
//	answer was "no", and the rebuild reported success:
//
//	  the binary on disk : 2026-11-29 15:41:32  (cmesh bf0472b)
//	  the running process: started 2026-11-25 17:08:20
//
//	The payload replaced /usr/local/bin/cmesh and did NOT restart the
//	unit, because it only restarted when the UNIT FILE had changed. A
//	new binary with an unchanged unit file is exactly the case where the
//	running process keeps executing the OLD code — the rebuild "worked",
//	the anchor on the network is still the old one, and nothing says so.
//
//	So the assertions here are about the SYSTEMD CALLS the payload makes:
//
//	  * the binary changed  → the service MUST be restarted;
//	  * nothing changed     → the service MUST NOT be restarted (that is
//	    what makes a second run change nothing);
//	  * the unit is not active after the payload ran → the payload MUST
//	    FAIL, because a rebuild that leaves the anchor dead and reports
//	    success is the worst outcome there is.
//
//	The payload needs root and it needs to believe systemd is present,
//	so the scenario runs INSIDE A CONTAINER: /run/systemd/system is
//	created there and `systemctl` is a stub that records every call.
//	The stub is what turns "did the payload restart the service?" into
//	an assertion instead of a hope.
package anchor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// harnessScript is the scenario that runs inside the container.
//
// It writes its verdict to stdout and exits non-zero on failure, so the
// Go test can assert on the exit code and show the output.
const harnessScript = `#!/bin/bash
# The payload, the unit and the harness all come from the repository.
ANCHOR=/repo/deploy/anchor
WORK=/work
PREFIX=$WORK/prefix
UNIT=$PREFIX/etc/systemd/system/cmesh-serve-discovery.service
LOG=$WORK/systemctl.log
FAILURES=0

fail() { echo "FAIL: $*"; FAILURES=$((FAILURES + 1)); }
ok()   { echo "ok: $*"; }

mkdir -p "$PREFIX/usr/local/bin" "$PREFIX/etc/cmesh" "$PREFIX/etc/systemd/system" "$WORK/stub"
chmod 0755 "$WORK" "$PREFIX"

# The unit installed on the host is BYTE-IDENTICAL to the repository's.
cp "$ANCHOR/systemd/cmesh-serve-discovery.service" "$UNIT"

# Two different binaries. The installed one differs from the source, so
# the first run has to REPLACE it.
printf 'installed binary v0\n' > "$PREFIX/usr/local/bin/cmesh"
printf 'source binary v1\n'    > "$WORK/bin-v1"

cat > "$WORK/discovery.env" <<EOF
CMESH_STATE=$PREFIX/var/lib/cmesh
CMESH_ADDR=:18080
CMESH_ANNOUNCE=127.0.0.1:18080
CMESH_PASSPHRASE=regression-passphrase
EOF

# The stub systemctl records every call. The mode file decides whether
# the unit reports itself as active.
cat > "$WORK/stub/systemctl" <<'STUBEOF'
#!/bin/sh
printf 'systemctl %s\n' "$*" >> "$CMESH_STUB_LOG"
case "$1" in
is-active)
  mode=$(cat /work/systemd-mode 2>/dev/null || echo active)
  if [ "$mode" = inactive ]; then echo inactive; exit 3; fi
  echo active
  exit 0
  ;;
esac
exit 0
STUBEOF
chmod 0755 "$WORK/stub/systemctl"

export CMESH_STUB_LOG=$LOG
export PATH=$WORK/stub:$PATH

# The payload believes systemd is present.
mkdir -p /run/systemd/system

run_payload() {
  local bin_src="$1"
  local out="$2"
  set +e
  CMESH_PREFIX="$PREFIX" \
  CMESH_DISCOVERY_ENV_SOURCE="$WORK/discovery.env" \
  CMESH_BIN_SRC="$bin_src" \
  CMESH_UNIT_SRC="$ANCHOR/systemd/cmesh-serve-discovery.service" \
  CMESH_SKIP_IDENTITY=1 \
    bash "$ANCHOR/host.sh" > "$out" 2>&1
  local rc=$?
  set -e
  echo $rc
}

restarted() { grep -q 'systemctl restart' "$LOG"; }

# ---------------------------------------------------------------------
# RUN 1: the binary differs from the installed one. The service MUST be
# restarted — otherwise the anchor keeps running the OLD code.
# ---------------------------------------------------------------------
: > "$LOG"
rc=$(run_payload "$WORK/bin-v1" "$WORK/run1.out")
echo "=== run 1 (exit $rc) ==="
cat "$WORK/run1.out"
echo "--- the systemd calls ---"
cat "$LOG"

if [ "$rc" != "0" ]; then
  fail "the first run exited $rc, want 0"
fi
if ! restarted; then
  fail "the binary was replaced but the service was NOT restarted: the anchor keeps running the old code"
else
  ok "the service was restarted after the binary changed"
fi

# ---------------------------------------------------------------------
# RUN 2: nothing changed. The service MUST NOT be restarted — a second
# run has to change nothing, and a restart is a change.
# ---------------------------------------------------------------------
: > "$LOG"
rc=$(run_payload "$WORK/bin-v1" "$WORK/run2.out")
echo "=== run 2 (exit $rc) ==="
cat "$WORK/run2.out"
echo "--- the systemd calls ---"
cat "$LOG"

if [ "$rc" != "0" ]; then
  fail "the second run exited $rc, want 0"
fi
if restarted; then
  fail "the second run restarted the service even though nothing changed"
else
  ok "the second run did not restart the service: nothing changed"
fi

# ---------------------------------------------------------------------
# RUN 3: the unit does not come up. The payload MUST FAIL. A rebuild
# that leaves the anchor dead and reports success is the worst outcome.
# ---------------------------------------------------------------------
echo inactive > /work/systemd-mode
: > "$LOG"
rc=$(run_payload "$WORK/bin-v1" "$WORK/run3.out")
echo "=== run 3 (the unit does not come up, exit $rc) ==="
cat "$WORK/run3.out"

if [ "$rc" = "0" ]; then
  fail "the payload exited 0 although the anchor is NOT active"
else
  ok "the payload failed when the anchor did not come up"
fi

echo "FAILURES=$FAILURES"
exit $FAILURES
`

// skipWithoutDocker skips unless the docker CLI is present AND the daemon
// answers this user. The second check is the one that matters: the test
// machines report docker.sock permission denials (2026-12-23, eight same-
// source failures), and a bare LookPath said "available" and lied — six
// tests then failed on an environment they were written to skip.
func skipWithoutDocker(t *testing.T, reason string) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not available: " + reason)
	}
	if err := exec.Command("docker", "info", "--format", "ok").Run(); err != nil {
		t.Skipf("the docker daemon is not usable by this user (%v): %s", err, reason)
	}
}

// runHostSystemdScenario runs the harness in a container.
//
// The container is the sandbox: it gives the payload root, it lets
// /run/systemd/system be created, and it keeps every file out of the
// developer's machine. If docker is not available the test SKIPS — it
// does not pretend to have checked something.
func runHostSystemdScenario(t *testing.T) {
	t.Helper()

	skipWithoutDocker(t, "the systemd scenario needs a container (root + /run/systemd/system)")

	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	work, err := os.MkdirTemp("", "cmesh-host-systemd-")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })

	harness := filepath.Join(work, "harness.sh")
	if err := os.WriteFile(harness, []byte(harnessScript), 0o755); err != nil {
		t.Fatalf("write harness: %v", err)
	}

	cmd := exec.Command("docker", "run", "--rm",
		"-v", repoRoot+":/repo:ro",
		"-v", work+":/work",
		"debian:bookworm-slim",
		"bash", "/work/harness.sh",
	)
	out, err := cmd.CombinedOutput()
	t.Logf("the harness output:\n%s", out)
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			t.Errorf("the scenario failed (exit %d):\n%s", ee.ExitCode(), out)
			return
		}
		t.Fatalf("docker: %v", err)
	}
}

// ★ THE SERVICE MUST BE RESTARTED WHEN THE BINARY CHANGED.
//
// This is the real-host defect: the payload replaced the binary and
// left the unit running the old executable.
func TestThePayloadRestartsTheServiceWhenTheBinaryChanged(t *testing.T) {
	runHostSystemdScenario(t)
}

// The scenario above asserts all three properties at once (restart on a
// binary change, no restart when nothing changed, failure when the unit
// does not come up). This test exists so the properties are visible in
// the test list rather than only inside one opaque scenario.
func TestThePayloadFailsWhenTheAnchorDoesNotComeUp(t *testing.T) {
	runHostSystemdScenario(t)
}

// ★ THE SCENARIO ITSELF MUST BE HONEST.
//
// A scenario that silently stopped asserting anything would report green
// forever. So the harness is checked for the assertions it is supposed
// to make: if one of them disappears, this test fails.
func TestTheSystemdScenarioStillAssertsWhatItIsFor(t *testing.T) {
	for _, want := range []string{
		"the binary was replaced but the service was NOT restarted",
		"the second run restarted the service even though nothing changed",
		"the payload exited 0 although the anchor is NOT active",
	} {
		if !strings.Contains(harnessScript, want) {
			t.Errorf("the scenario no longer asserts %q", want)
		}
	}
}
