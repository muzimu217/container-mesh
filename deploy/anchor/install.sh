#!/usr/bin/env bash
# Install the container-mesh discovery anchor on a host.
#
# ★ WHY THIS EXISTS.
#   The anchor is the one node the whole network depends on: it holds the
#   account key, the roster and the panel token. When its host is
#   reinstalled, all of it is gone, and putting it back was a page of
#   notes plus a session of guessing.
#
#   This is the local half: it builds the binary for the target's
#   platform, ships the payload, runs deploy/anchor/host.sh on the
#   target, and then READS THE EVIDENCE BACK (the version the host runs
#   and the state of the unit). A rebuild that prints what it did and
#   leaves nothing to verify is a rebuild nobody trusts.
#
# ★ IT DOES NOT GENERATE THE IDENTITY.
#   The identity is the one thing that cannot be regenerated for free: a
#   new account key invalidates every certificate the network holds, so
#   every member has to join again. The payload only creates one when it
#   is missing, and it SAYS SO LOUDLY when it does.
#
# Usage:
#   deploy/anchor/install.sh root@host
#
# Optional environment variables:
#   CMESH_DISCOVERY_ENV_SOURCE   a local discovery.env to install on the
#                                target (the payload refuses to invent one)
#   CMESH_SKIP_IDENTITY=1        do not create the identity on the target
#   CMESH_VERSION                the version string to stamp into the
#                                binary (default: git describe)
#   CMESH_GOARCH                 default amd64
#   DRY_RUN=1                    print the commands instead of running them
#
# It does NOT:
#   * touch the hub, the member nodes, or anything else on the host
#   * print or transfer a panel token
#   * write anything outside the paths it names
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"

say() { printf '  %s\n' "$*"; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "missing: $1" >&2; exit 1; }; }

TARGET="${1:-}"
if [ -z "$TARGET" ]; then
	echo "usage: deploy/anchor/install.sh root@host" >&2
	exit 2
fi

GOOS="${CMESH_GOOS:-linux}"
GOARCH="${CMESH_GOARCH:-amd64}"
VERSION="${CMESH_VERSION:-}"
if [ -z "$VERSION" ]; then
	VERSION="$(git -C "$REPO" describe --tags --always --dirty 2>/dev/null || echo dev)"
fi

UNIT_NAME="cmesh-serve-discovery.service"
# ★ THE STAGING DIRECTORY IS NAMED, NOT HARD-CODED.
#
# It has to be overridable for two reasons: the operator may want it
# somewhere other than /tmp (a host with a small /tmp, a host with
# noexec on /tmp), and the regression needs to run the whole installer
# against a sandbox instead of the real /tmp of the developer's machine.
#
# The default is unchanged: /tmp/cmesh-anchor-install.
STAGE="${CMESH_STAGE:-/tmp/cmesh-anchor-install}"
# The binary path on the TARGET — the evidence has to be read from the
# file that was actually installed, not from whatever `cmesh` happens to
# be first on the PATH. It is overridable so the regression can run the
# whole installer against a sandbox.
BIN_PATH="${CMESH_BIN_PATH:-/usr/local/bin/cmesh}"

need ssh
need scp
need go

# DRY_RUN prints every command instead of running it. It is how the
# operator checks what the script WOULD do before it touches a host.
DRY_RUN="${DRY_RUN:-0}"
run() {
	if [ "$DRY_RUN" = "1" ]; then
		printf '  DRY-RUN %s\n' "$*"
		return 0
	fi
	"$@"
}

echo "=== building the anchor binary for $GOOS/$GOARCH ==="
# Cross-compile: the anchor runs on the server, not on the laptop that
# built it. (The repo used to carry a darwin/arm64 binary, which could
# not run on the server at all.)
#
# The version MUST be stamped: a binary built without it reports "dev",
# and the @info verb would then tell an operator that their peer runs
# "dev" instead of the version they installed. Same form as CI.
BUILD_OUT="$(mktemp)"
trap 'rm -f "$BUILD_OUT"' EXIT
CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build \
	-trimpath \
	-ldflags "-X github.com/muzimu217/container-mesh/internal/cli.Version=$VERSION" \
	-o "$BUILD_OUT" "$REPO/cmd/cm"
say "built for $GOOS/$GOARCH, version $VERSION"

echo "=== staging the payload ==="
# ★ THE STAGING DIRECTORY MUST EXIST BEFORE ANYTHING IS PUT IN IT.
# (Round 129.) The scp calls below write into $STAGE, but the
# directory was only created later — in the `mkdir -p` that runs with
# the payload. So the very first scp failed with "dest open
# /tmp/cmesh-anchor-install/cmesh.install: No such file or directory",
# and the install never started.
#
# ★ THE DRY RUN DID NOT SHOW IT. DRY_RUN prints the commands instead
# of running them, and the printed scp looks fine — the missing
# directory is not in the command, it is in what the command assumes.
# So the dry run was green and the real run failed on its first step.
#
# Creating it first is one line, and it makes the dry run honest too
# (the directory is created by the same command that uses it).
run ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$TARGET" \
	"mkdir -p $STAGE"
run scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
	"$BUILD_OUT" "$TARGET:$STAGE/cmesh.install"
run scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
	"$HERE/host.sh" "$TARGET:$STAGE/host.sh"
run scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
	"$HERE/systemd/$UNIT_NAME" "$TARGET:$STAGE/$UNIT_NAME"

ENV_SRC="${CMESH_DISCOVERY_ENV_SOURCE:-}"
if [ -n "$ENV_SRC" ]; then
	if [ ! -f "$ENV_SRC" ]; then
		echo "the environment file source $ENV_SRC does not exist" >&2
		exit 1
	fi
	run scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
		"$ENV_SRC" "$TARGET:$STAGE/discovery.env"
	say "staged the environment file from $ENV_SRC"
else
	say "no environment file to stage: the one on the target will be kept"
fi

echo "=== running the payload on $TARGET ==="
REMOTE_ENV=(
	"CMESH_BIN_SRC=$STAGE/cmesh.install"
	"CMESH_UNIT_SRC=$STAGE/$UNIT_NAME"
)
if [ -n "$ENV_SRC" ]; then
	REMOTE_ENV+=("CMESH_DISCOVERY_ENV_SOURCE=$STAGE/discovery.env")
fi
if [ -n "${CMESH_SKIP_IDENTITY:-}" ]; then
	REMOTE_ENV+=("CMESH_SKIP_IDENTITY=$CMESH_SKIP_IDENTITY")
fi

# ★ THE ENVIRONMENT MUST BE SET WITH `env`, NOT PASSED AS ARGUMENTS.
# (Round 129.) `printf '%q '` quotes each word, so "VAR=value" became ONE
# quoted word — a positional ARGUMENT to the script, not an assignment.
# The payload therefore started with CMESH_UNIT_SRC unset and fell
# back to its default ($HERE/systemd/$UNIT_NAME), which is not where
# the file was staged — so it stopped with "the unit file
# /tmp/cmesh-anchor-install/systemd/cmesh-serve-discovery.service does
# not exist".
#
# ★ The staged file was right there, in the staging root. The payload
# never saw the path.
#
# `env` in front of the assignments is what makes them assignments.
	REMOTE_CMD="$(printf '%q ' env "${REMOTE_ENV[@]}" bash "$STAGE/host.sh")"
run ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$TARGET" \
	"mkdir -p $STAGE && $REMOTE_CMD"

# ★ THE CLEANUP REMOVES THE FILES THIS SCRIPT CREATED, ONE BY ONE.
#
# It used to be `rm -rf $STAGE`. A recursive delete on a path that comes
# from a variable is the shape of the Round 98 incident — a delete whose
# path was resolved wrongly took a host's filesystem root with it. The
# staging directory holds only what this script put there, and it is
# emptied by name; `rmdir` then removes the directory and REFUSES to
# remove a non-empty one, so anything unexpected in there is left for a
# human to look at instead of being deleted.
CLEANUP_CMD="rm -f"
for f in cmesh.install host.sh "$UNIT_NAME" discovery.env; do
	CLEANUP_CMD="$CLEANUP_CMD $STAGE/$f"
done
CLEANUP_CMD="$CLEANUP_CMD; rmdir $STAGE 2>/dev/null || true"
run ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$TARGET" \
	"$CLEANUP_CMD"

echo
echo "=== reading the evidence back from the host ==="
# ★ THE EVIDENCE MUST BE ABLE TO FAIL.
#
# The read-back ran `systemctl status ... || true`, and the `|| true`
# swallowed the failure: a rebuild that left the anchor DEAD printed the
# evidence and exited 0. The evidence exists to be trusted — if it cannot
# prove the service is up, the rebuild has NOT succeeded.
#
# So the evidence is three separate facts, each checked on its own:
#     * the INSTALLED binary reports its version;
#     * the unit is ACTIVE (it is serving right now);
#     * the unit is ENABLED (it comes back after a reboot).
#
# ★ The version is read from the INSTALLED PATH, not from `cmesh` on the
# PATH: `cmesh` on the PATH is whatever the operator's PATH resolves to,
# which is not necessarily the file this script installed. On a host
# where the installer's PATH and the operator's PATH differ, the two
# answers are two different binaries.
#
# ★ The checks are `&&`-chained, not `;`-chained: with `;` the exit code
# is the LAST command's, so a dead anchor behind an enabled unit still
# looks like success.
EVIDENCE_CMD="$BIN_PATH version"
EVIDENCE_CMD="$EVIDENCE_CMD && systemctl is-active $UNIT_NAME"
EVIDENCE_CMD="$EVIDENCE_CMD && systemctl is-enabled $UNIT_NAME"

if ! run ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$TARGET" \
	"$EVIDENCE_CMD"; then
	cat >&2 <<EOF

  !! THE EVIDENCE IS NOT GOOD: the anchor did not come up.

  The rebuild wrote the files and (re)started the unit, but the read-back
  could not confirm that $UNIT_NAME is ACTIVE and ENABLED.

  Read the journal on the host — it says why:
     journalctl -u $UNIT_NAME -n 50
  And read the unit's own view:
     systemctl status $UNIT_NAME --no-pager

  The identity and the files are in place, so once the cause is fixed,
  run this script again: the second run changes nothing except the
  service.
EOF
	exit 1
fi

echo
echo "=== the anchor's own view of itself ==="
run ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$TARGET" \
	"systemctl status $UNIT_NAME --no-pager -n 20 || true"

cat <<EOF

=== next steps (they are NOT done by this script) ===

  1. if the payload says the identity was rebuilt, EVERY member has to
     join again: a new account key invalidates the certificates the old
     one signed.

  2. the environment file (/etc/cmesh/discovery.env) is the operator's:
     it carries CMESH_STATE, CMESH_ADDR, CMESH_ANNOUNCE and
     CMESH_PASSPHRASE, and the script refuses to invent it.

  3. the panel token is never printed. If the payload generated one, it
     is in /etc/cmesh/panel-token on the host (root:cmesh, 0640); read
     it there when the panel asks for it.

  4. the order: the anchor first, then the members rejoin. The
     coordination channel is not in this list any more: it moved to the
     group chat and its own module was retired with it. See README.md.
EOF
