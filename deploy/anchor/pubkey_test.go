// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Regression for the CMESH_ACCOUNT_PUB check in deploy/anchor/host.sh.
//
// ★ WHAT THIS PROVES.
//
//	`cmesh account show` prints the account public key in TWO forms:
//
//	  pubkey.b64 zJ7c0ba18ca2c4d032b71aeb2d37e33a006fe5fe973044228
//	  pubkey.hex 5c28fde889c5e623b7c0ba18ca2c4d032b71aeb2d37e33a006fe5fe973044228
//
//	Both forms are ACCEPTED by `--account-pub` (internal/cli/discovery.go,
//	parsePubKeyString). And the environment file on the authorized host
//	holds the HEX form.
//
//	The payload read the BASE64 form out of `account show` and compared
//	it against the hex form in the environment file as STRINGS. They are
//	the same key — base64-decoded, the base64 form IS the hex form — but
//	they are not the same STRING, so the comparison always said
//	"does NOT match".
//
//	★ WHAT THAT LOOKED LIKE ON THE REAL HOST.
//
//	Every rebuild printed:
//
//	  !! CMESH_ACCOUNT_PUB in /etc/cmesh/discovery.env does NOT match the
//	  !! account key on this host.
//	  !! The anchor will refuse every enrollment until they match.
//
//	...while the two keys were byte-for-byte the same key. The warning
//	names the one failure an operator cannot act on (it says "not
//	changed by this script: the account key on disk is the one that
//	counts"), and it is printed on EVERY run of a healthy anchor. A
//	warning that is always false trains the reader to ignore warnings.
//
//	So the assertions here are about the COMPARISON, and they are made
//	against the real encodings — the hex form in the file, the base64
//	form on stdout — because that is where the two forms meet.
package anchor

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The two forms of ONE key, as they appear on the authorized host.
//
// The base64 form is what `cmesh account show` prints FIRST, and it is
// what the payload read. The hex form is what /etc/cmesh/discovery.env
// holds.
//
// These are the SAME key: the base64 decodes to exactly the hex.
const (
	accountPubB64 = "XCj96InF5iO3wLoYyixNAytxrrLTfjOgBv5f6XMEQig="
	accountPubHex = "5c28fde889c5e623b7c0ba18ca2c4d032b71aeb2d37e33a006fe5fe973044228"
)

// buildForContainer builds a cmesh for the container's platform.
//
// The scenario needs a real binary: it creates a real account and reads
// the real public key back. So the binary has to be the one the
// CONTAINER can execute.
//
// ★ THE ARCHITECTURE IS THE CONTAINER'S, NOT A CONSTANT.
//
// The comment used to say "the container is linux/amd64, so that is
// what is built" — and that was a hard-coded assumption that broke on
// an arm64 host.
//
// ★ What it looked like: the binary was mounted into the container and
// the payload ran it. The kernel refused it with "Exec format error",
// and because the payload's helper falls back to running a command
// through a shell, the shell then tried to INTERPRET the ELF file as a
// script. The output was a hundred lines of
//
//	/work/prefix/usr/local/bin/cmesh: 1: <binary garbage>: not found
//
// ★ ★ which names neither the architecture nor the real cause — and
// the shell's "not found" is about a SCRIPT, not about a kernel that
// would not exec a binary. I read that output for a long time before
// checking the daemon's architecture.
//
// So the architecture is now taken from the daemon that will run the
// container, and the build follows it.
func buildForContainer() (string, error) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "cmesh-pubkey-bin-")
	if err != nil {
		return "", err
	}
	out := filepath.Join(dir, "cmesh")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/cm")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+containerArch())
	if b, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return "", fmt.Errorf("go build: %v\n%s", err, b)
	}
	return out, nil
}

// containerArch returns the architecture of the Docker daemon, which is
// the architecture every container it runs has.
//
// It asks the daemon rather than the host: on an arm64 laptop the
// daemon can still be running linux/amd64 (a remote or a colima VM in
// amd64 mode), and then a container started from it is amd64 too.
//
// ★ THE FALLBACK IS THE HOST'S ARCHITECTURE, NOT A CONSTANT.
//
// The first version of this returned "amd64" when the daemon could not
// be asked, and that was the very bug this function exists to fix: on
// an arm64 host the fallback built an amd64 binary, the kernel refused
// it, and the payload's helper fell back to running it through a
// shell, which produced a hundred lines of binary garbage and the word
// "not found".
//
// ★ And the fallback is nearly unreachable: the scenario skips when
// docker is missing, so a broken daemon means the test does not run at
// all. A fallback that is both wrong and unreachable is worth fixing
// anyway — but it must not be the wrong answer.
//
// The host's architecture is the right guess when the daemon cannot
// answer, because a local daemon almost always shares the host's.
func containerArch() string {
	cmd := exec.Command("docker", "version", "--format", "{{.Server.Arch}}")
	b, err := cmd.Output()
	if err == nil {
		arch := strings.TrimSpace(string(b))
		switch arch {
		case "arm64", "amd64":
			return arch
		}
	}
	// ★ The daemon did not answer. The host is the best guess left.
	//
	// ★ It is NOT the host's GOARCH: this binary is built for LINUX,
	// and a darwin host's GOARCH is still the right CPU family — but
	// the spelling differs (arm64 on both, but "amd64" for linux/386
	// would be "386" on darwin). So the two are mapped explicitly.
	switch runtime.GOARCH {
	case "arm64":
		return "arm64"
	case "amd64":
		return "amd64"
	default:
		return "amd64"
	}
}

// ★ THE TWO FORMS MUST BE RECOGNIZED AS THE SAME KEY.
//
// The comparison has to be on the DECODED key, not on the string: the
// environment file may hold either form, and `account show` prints
// both.
func TestTheTwoEncodingsOfOneKeyAreTheSameKey(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(accountPubB64)
	if err != nil {
		t.Fatalf("the base64 form does not decode: %v", err)
	}
	if got := hex.EncodeToString(raw); got != accountPubHex {
		t.Errorf("the base64 form decodes to %s, want %s", got, accountPubHex)
	}
}

// ★ THE PAYLOAD MUST COMPARE THE DECODED KEYS.
//
// This is the assertion on the fix: the payload has to read the hex
// line (or decode the base64 one) and compare the KEYS, so a healthy
// anchor does not get a mismatch warning on every rebuild.
//
// The check is made on the payload's own output, in a container, with a
// REAL identity: the account is created, the public key is written into
// the environment file in the HEX form (the form the real host uses),
// and the payload is run again. The second run must NOT say the keys do
// not match.
func TestThePayloadDoesNotWarnAboutAKeyThatDoesMatch(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not available: the scenario needs a container (root + a real identity)")
	}

	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	work, err := os.MkdirTemp("", "cmesh-pubkey-")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })

	// The scenario needs a REAL cmesh: it creates a real account and
	// reads the real public key back. The binary is built for the
	// container's platform — the harness copies it into the prefix.
	binSrc, err := buildForContainer()
	if err != nil {
		t.Fatalf("build the cmesh for the container: %v", err)
	}

	harness := filepath.Join(work, "harness.sh")
	if err := os.WriteFile(harness, []byte(pubkeyHarness), 0o755); err != nil {
		t.Fatalf("write harness: %v", err)
	}

	cmd := exec.Command("docker", "run", "--rm",
		"-v", repoRoot+":/repo:ro",
		"-v", work+":/work",
		"-v", binSrc+":/opt/cmesh.bin:ro",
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

// pubkeyHarness runs the payload twice against a REAL identity.
//
// The first run creates the account and writes the account public key
// into the environment file — in the HEX form, the form the authorized
// host actually uses. The second run then checks that key against the
// account on disk.
//
// The second run must NOT report a mismatch: the two are the same key.
const pubkeyHarness = `#!/bin/bash
ANCHOR=/repo/deploy/anchor
WORK=/work
PREFIX=$WORK/prefix
STATE=$PREFIX/var/lib/cmesh
ETC=$PREFIX/etc/cmesh
ENV_FILE=$ETC/discovery.env
FAILURES=0

fail() { echo "FAIL: $*"; FAILURES=$((FAILURES + 1)); }
ok()   { echo "ok: $*"; }

mkdir -p "$PREFIX/usr/local/bin" "$ETC" "$WORK"
chmod 0755 "$WORK" "$PREFIX"

cp /opt/cmesh.bin "$PREFIX/usr/local/bin/cmesh"

# The environment file WITHOUT the account public key: the payload fills
# it in from the account it creates.
cat > "$ENV_FILE" <<EOF
CMESH_STATE=$STATE
CMESH_ADDR=:18080
CMESH_ANNOUNCE=127.0.0.1:18080
CMESH_PASSPHRASE=pubkey-regression-passphrase
EOF
chmod 0600 "$ENV_FILE"

run_payload() {
  local out="$1"
  set +e
  CMESH_PREFIX="$PREFIX" \
  CMESH_DISCOVERY_ENV_SOURCE="$ENV_FILE" \
  CMESH_BIN_SRC="$PREFIX/usr/local/bin/cmesh" \
  CMESH_UNIT_SRC="$ANCHOR/systemd/cmesh-serve-discovery.service" \
    bash "$ANCHOR/host.sh" > "$out" 2>&1
  local rc=$?
  set -e
  echo $rc
}

echo "=== run 1 (creates the identity) ==="
rc=$(run_payload "$WORK/run1.out")
cat "$WORK/run1.out"
if [ "$rc" != "0" ]; then fail "the first run exited $rc, want 0"; fi

# The account public key the payload wrote into the environment file.
INSTALLED=$(grep "^CMESH_ACCOUNT_PUB=" "$ENV_FILE" | cut -d= -f2-)
echo "the installed CMESH_ACCOUNT_PUB is: $INSTALLED"

# The account public key on disk, in BOTH forms.
PASS=$(grep "^CMESH_PASSPHRASE=" "$ENV_FILE" | cut -d= -f2-)
ON_DISK=$(CMESH_PASSPHRASE="$PASS" "$PREFIX/usr/local/bin/cmesh" account show --state "$STATE" 2>/dev/null)
B64=$(printf '%s\n' "$ON_DISK" | awk '/^pubkey\.b64 /{print $2; exit}')
HEX=$(printf '%s\n' "$ON_DISK" | awk '/^pubkey\.hex /{print $2; exit}')
echo "on disk (b64): $B64"
echo "on disk (hex): $HEX"

if [ -z "$INSTALLED" ]; then
  fail "the payload wrote no CMESH_ACCOUNT_PUB into the environment file"
fi

# ★ THE REAL HOST'S SHAPE: the environment file holds the HEX form.
#
# The payload wrote the base64 form on a fresh install, but the
# authorized host's file has the hex form — and the payload's check
# compared the two as STRINGS, so it reported a mismatch between two
# forms of the same key.
#
# So the environment file is REWRITTEN into the hex form — the form the
# real host has — and the payload is run again. It must NOT report a
# mismatch.
#
# The line is REPLACED, not appended: env_get returns the FIRST match,
# so an appended second line would leave the base64 form in place and
# the scenario would test nothing.
sed -i "s|^CMESH_ACCOUNT_PUB=.*|CMESH_ACCOUNT_PUB=$HEX|" "$ENV_FILE"
echo "the environment file now holds the hex form, as on the real host:"
grep "^CMESH_ACCOUNT_PUB=" "$ENV_FILE"

echo "=== run 2 (the account already exists: nothing is rebuilt) ==="
rc=$(run_payload "$WORK/run2.out")
cat "$WORK/run2.out"
if [ "$rc" != "0" ]; then fail "the second run exited $rc, want 0"; fi

# ★ THE ASSERTION. A healthy anchor must not be told its key does not
# match — on the real host the two forms are the same key and the
# warning was printed on every rebuild.
if grep -q 'does NOT match the account key' "$WORK/run2.out"; then
  fail "the second run reported a mismatch between two forms of the SAME key:
$(grep -A3 'does NOT match' "$WORK/run2.out")"
else
  ok "the second run did not report a mismatch"
fi

if grep -q 'the account public key in the environment file matches the account on disk' "$WORK/run2.out"; then
  ok "the second run said the key matches"
fi

echo "FAILURES=$FAILURES"
exit $FAILURES
`
