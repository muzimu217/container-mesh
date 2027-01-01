#!/usr/bin/env bash
# Offline regression tests for the deploy bundle (M5-31):
#   packaging/build-deploy-bundle.sh   the builder
#   packaging/deploy-bundle/*          the templates that ship in a bundle
#
# WHAT THIS PROVES.
#   1. The builder's output-directory guard is load-bearing. The guard is
#      packaging/build-release.sh's whitelist (physical paths, repository
#      fence, real-TMPDIR whitelist) and it sits one line ahead of a
#      `rm -rf`. EVERY guard invocation — the original builder and the
#      mutated copies alike — runs under THE BARRIER: `env -i` with a
#      PATH that holds the three read-only commands the builder needs
#      before its decision and an rm that is not rm (it logs the request
#      and deletes nothing). A guard bug costs a log line, not a
#      directory — whatever copy reaches the delete line, the delete line
#      cannot delete. The red-checks then strip the fence and the accept
#      arm from further copies and prove those mutations are what keeps
#      the wall standing.
#
#      The mutated copies live DIRECTLY in packaging/ (not in a scratch
#      subdirectory): the builder's second line is
#      `cd "$(dirname "$0")/.."`, so a copy one level deeper would
#      resolve the repository — and the templates it must find before the
#      guard — against the wrong root, and every case would prove
#      nothing. From packaging/ the copies behave exactly like the
#      original except the one mutated line. (Measured the hard way on
#      2027-01-01: a copy in a scratch dir failed its template check;
#      the same mistake WITHOUT the barrier is what deleted a scratch
#      worktree once — packaging/build_release_test.sh's header tells
#      that story, and the barrier below is why it cannot repeat here.)
#
#   2. A real build produces the four bundles plus SHA256SUMS.deploy,
#      every archive extracts to the exact four-file manifest, and no
#      credential-shaped literal rides in any of them.
#   3. The unit templates carry the load-bearing lines: the member's
#      ExecStart joins with --cred-file (the credential SLOT, never a
#      credential), Restart=on-failure, the start limit in [Unit].
#   4. install-deploy.sh: DESTDIR staging lands bin/unit/README under the
#      fake root and touches nothing outside it; a custom PREFIX rewrites
#      the installed unit's ExecStart; no systemd on the host (or
#      CMESH_SKIP_SYSTEMD=1) is a skip notice, not an error, and a missing
#      credential prints WHERE to put it and HOW to start; with systemd
#      present (a stub systemctl records the calls) the member is enabled
#      but NOT started while the slot is empty.
#
# Nothing here installs systemd, creates users on the host, or talks to a
# real systemctl. The test refuses to run as root: the fake-systemd run
# is safe only while it cannot create real users or groups.
set -eu
export LC_ALL=C

ROOT=$(cd -- "$(dirname "$0")/.." && pwd)
BUILDER="$ROOT/packaging/build-deploy-bundle.sh"
TEMPLATES="$ROOT/packaging/deploy-bundle"
PACKDIR="$ROOT/packaging"

if [ "$(id -u)" -eq 0 ]; then
    printf 'REFUSING TO RUN: this test drives a stub systemctl and must not run as root\n' >&2
    exit 1
fi

SCRATCH=${CMESH_DEPLOY_TEST_SCRATCH:-}
if [ -z "$SCRATCH" ]; then
    SCRATCH=$(mktemp -d)
fi
mkdir -p "$SCRATCH"
MUT_LOGGER="$PACKDIR/.m531-guard-probe.$$.sh"
MUT_NOFENCE="$PACKDIR/.m531-nofence.$$.sh"
MUT_WALL="$PACKDIR/.m531-wall.$$.sh"
trap 'rm -rf "$SCRATCH" "$MUT_LOGGER" "$MUT_NOFENCE" "$MUT_WALL" 2>/dev/null || true' EXIT INT TERM
# Physical resolution: on macOS /var is a symlink to /private/var, and
# the builder compares physical paths.
SCRATCH_PHYS=$(cd "$SCRATCH" && pwd -P)
PROBE_TMP="$SCRATCH/probe-tmp"
mkdir -p "$PROBE_TMP"

PASS=0
FAIL=0

ok() { PASS=$((PASS + 1)); }
bad() {
    FAIL=$((FAIL + 1))
    printf 'FAIL: %s\n' "$*" >&2
}

# assert_rc <want_rc> <desc> <command...> — runs the command, captures
# combined output into OUT, compares the exit status.
OUT=""
assert_rc() {
    want=$1
    desc=$2
    shift 2
    set +e
    OUT=$("$@" 2>&1)
    rc=$?
    set -e
    if [ "$rc" -eq "$want" ]; then
        ok
    else
        bad "$desc (rc=$rc, want $want); output:
$OUT"
    fi
}

# assert_true <desc> <command...> — ok when the command succeeds.
assert_true() {
    desc=$1
    shift
    if "$@"; then
        ok
    else
        bad "$desc"
    fi
}

# assert_grep <file> <fixed_string> <desc>
assert_grep() {
    if grep -qF -- "$2" "$1"; then
        ok
    else
        bad "$3: '$2' not found in $1"
    fi
}

# assert_absent <file> <fixed_string> <desc>
assert_absent() {
    if grep -qF -- "$2" "$1"; then
        bad "$3: '$2' must not be in $1"
    else
        ok
    fi
}

# ---------------------------------------------------------------------------
# 0. READ THE SCRIPTS BEFORE RUNNING ANYTHING. The guard cases below are
#    safe only while the barrier (section 1) intercepts every rm.
# ---------------------------------------------------------------------------
for f in "$BUILDER" "$TEMPLATES/install-deploy.sh"; do
    if bash -n "$f"; then
        ok
    else
        bad "bash -n fails on $f"
    fi
done

grep -q 'must be under a temporary directory' "$BUILDER" ||
    { printf 'REFUSING TO RUN: the builder lost its output-directory whitelist\n' >&2; exit 1; }
# shellcheck disable=SC2016  # the literal line is the whole point
grep -q '^rm -rf "\$OUT_ABS"$' "$BUILDER" ||
    { printf 'REFUSING TO RUN: the builder no longer deletes with the single rm -rf line; the barrier probes and red-checks are anchored to that exact line\n' >&2; exit 1; }
grep -q 'release hygiene gate' "$BUILDER" ||
    { printf 'REFUSING TO RUN: the builder lost its release hygiene gate\n' >&2; exit 1; }
ok
ok
ok

# The installer must NEVER delete anything — that is a documented safety
# property, pinned here so it cannot regress silently.
if grep -qE '(^|[;&|[[:space:]])rm([[:space:]]|$)' "$TEMPLATES/install-deploy.sh"; then
    bad "install-deploy.sh must not contain an rm call (it only creates and copies)"
else
    ok
fi

# ---------------------------------------------------------------------------
# 1. THE BARRIER. A PATH holding exactly the three read-only commands the
#    builder runs before its decision (dirname, basename, grep), an rm
#    that writes the request down and deletes nothing, and nothing else —
#    `env -i`, so nothing inherited can put a real rm back in reach.
# ---------------------------------------------------------------------------
STUB="$SCRATCH/stub"
LOG="$SCRATCH/delete-requests.log"
mkdir -p "$STUB"
: > "$LOG"
for c in dirname basename grep; do
    made=''
    for cand in /usr/bin/$c /bin/$c; do
        if [ -f "$cand" ] && [ -x "$cand" ]; then
            ln -sf "$cand" "$STUB/$c"
            made=1
            break
        fi
    done
    if [ -n "$made" ]; then
        ok
    else
        printf 'no read-only %s found for the stub PATH\n' "$c" >&2
        exit 1
    fi
done
cat > "$STUB/rm" <<'STUB_RM'
#!/bin/sh
# Not rm: it writes down what it was asked to delete, and deletes nothing.
printf '%s\n' "rm $*" >> "$CMESH_DELETE_LOG"
exit 127
STUB_RM
chmod 0755 "$STUB/rm"

BASH_PROG=$(command -v bash || true)
[ -n "$BASH_PROG" ] || { printf 'bash is not in PATH\n' >&2; exit 1; }

with_stub() { # with_stub <tmpdir> <command...>
    tmp=$1
    shift
    env -i PATH="$STUB" CMESH_DELETE_LOG="$LOG" TMPDIR="$tmp" "$@"
}

# PROVE THE BARRIER on a harmless probe before any real path is named.
PROBE="$PROBE_TMP/probe-file"
printf 'still here\n' > "$PROBE"
: > "$LOG"
set +e
# shellcheck disable=SC2016  # "$1" must reach the inner bash literally
with_stub "$PROBE_TMP" "$BASH_PROG" -c 'rm -rf "$1"' rm "$PROBE" > /dev/null 2>&1
probe_rc=$?
set -e
requests=$(cat "$LOG")
if [ "$probe_rc" -eq 127 ] && [ -f "$PROBE" ] && [ "$requests" = "rm -rf $PROBE" ]; then
    ok
else
    bad "the barrier probe failed (rc=$probe_rc, probe present: $([ -f "$PROBE" ] && echo yes || echo no), logged: '$requests') — nothing else may run"
    exit 1
fi

# run_guard <script> <version> <outdir> [tmpdir] — one guarded builder
# invocation; RC / OUT / REQUESTS are set for the checks below.
run_guard() {
    script=$1
    version=$2
    outdir=$3
    tmp=${4:-$PROBE_TMP}
    : > "$LOG"
    set +e
    OUT=$(with_stub "$tmp" "$BASH_PROG" "$script" "$version" "$outdir" 2>&1)
    RC=$?
    set -e
    REQUESTS=$(cat "$LOG")
}

# ---------------------------------------------------------------------------
# 2. GUARD REFUSALS against the ORIGINAL builder. Each refusal must exit 2
#    with its reason and log NO delete request.
# ---------------------------------------------------------------------------
run_guard "$BUILDER" "not-a-version" "$PROBE_TMP/never-created"
if [ "$RC" -eq 2 ] && printf '%s' "$OUT" | grep -q "must start with 'v'" && [ -z "$REQUESTS" ]; then
    ok
else
    bad "a non-v version must be refused with no delete request (rc=$RC, requests='$REQUESTS')"
fi

run_guard "$BUILDER" "v1.0.0" "$PROBE_TMP"
if [ "$RC" -eq 2 ] && printf '%s' "$OUT" | grep -q 'temporary directory itself' && [ -z "$REQUESTS" ]; then
    ok
else
    bad "the temporary directory itself must be refused with no delete request (rc=$RC, requests='$REQUESTS')"
fi

REPO_PHYS=$(cd "$ROOT" && pwd -P)
run_guard "$BUILDER" "v1.0.0" "$REPO_PHYS"
if [ "$RC" -eq 2 ] && printf '%s' "$OUT" | grep -q 'repository directory itself' && [ -z "$REQUESTS" ]; then
    ok
else
    bad "the repository directory must be refused with no delete request (rc=$RC, requests='$REQUESTS')"
fi

# An ANCESTOR of the repository (which contains it): the repository fence
# fires before the whitelist, whatever the temporary directory is.
run_guard "$BUILDER" "v1.0.0" "$REPO_PHYS/.."
if [ "$RC" -eq 2 ] && printf '%s' "$OUT" | grep -q 'contains the repository' && [ -z "$REQUESTS" ]; then
    ok
else
    bad "a directory containing the repository must be refused with no delete request (rc=$RC, requests='$REQUESTS')"
fi

# A path under the real temporary area but NOT under this run's TMPDIR:
# the whitelist refuses it. The path is a sibling of the scratch dir, so
# even a broken guard would only ever name scratch space — and the
# barrier turns even that into a log line.
run_guard "$BUILDER" "v1.0.0" "$SCRATCH_PHYS-sibling-deploy-out"
if [ "$RC" -eq 2 ] && printf '%s' "$OUT" | grep -q 'must be under a temporary directory' && [ -z "$REQUESTS" ]; then
    ok
else
    bad "a path outside this run's temporary directory must be refused with no delete request (rc=$RC, requests='$REQUESTS')"
fi

# THE ACCEPT CASE: the legitimate shape reaches the delete line — where
# the barrier's rm logs it — with exactly the physical path as the
# request, and nothing is created (the stub exits before the build).
run_guard "$BUILDER" "v1.0.0" "$PROBE_TMP/accept-probe"
if [ "$RC" -eq 127 ] && [ "$REQUESTS" = "rm -rf $SCRATCH_PHYS/probe-tmp/accept-probe" ]; then
    ok
else
    bad "the legitimate path must reach exactly one delete request (rc=$RC, requests='$REQUESTS')"
fi

# ---------------------------------------------------------------------------
# 3. RED-CHECKS: mutate the guard away and watch the copy reach the
#    delete line (the barrier turns that into a log line too). A guard
#    that never fires is a wall, not a guard.
# ---------------------------------------------------------------------------
# The stripped-fence red-check needs the repository to sit under the
# temporary directory the copy is given (the scratch-worktree layout,
# /tmp/<worktree>); /tmp resolves physically to /private/tmp on macOS.
SYSTEM_TMP_PHYS=$(dirname "$SCRATCH_PHYS")
if [ -d /private/tmp ]; then
    private_tmp_phys=$(cd /private/tmp && pwd -P)
    case "$REPO_PHYS/" in
        "$private_tmp_phys"/*) SYSTEM_TMP_PHYS="$private_tmp_phys" ;;
    esac
fi
case "$REPO_PHYS/" in
    "$SYSTEM_TMP_PHYS"/*)
        # shellcheck disable=SC2016  # single quotes keep the sed program literal
        sed 's|^REPO_PHYS="\$(pwd -P)"$|REPO_PHYS="/cmesh-deploy-nofence-nonexistent"|' "$BUILDER" > "$MUT_NOFENCE"
        if grep -q '^REPO_PHYS="/cmesh-deploy-nofence-nonexistent"$' "$MUT_NOFENCE"; then
            ok
        else
            bad "the fence mutation did not apply: the sentinel REPO_PHYS is not in the copy"
        fi
        run_guard "$MUT_NOFENCE" "v1.0.0" "$REPO_PHYS" "$SYSTEM_TMP_PHYS"
        if [ "$RC" -eq 127 ] && [ "$REQUESTS" = "rm -rf $REPO_PHYS" ] && [ -f "$ROOT/go.mod" ]; then
            ok
        else
            bad "with the fence stripped, the repository path must reach the delete line (rc=$RC, requests='$REQUESTS')"
        fi
        ;;
    *)
        printf 'note: repository %s is not under %s; the stripped-fence red-check is skipped here\n' "$REPO_PHYS" "$SYSTEM_TMP_PHYS"
        ;;
esac

# No accept arm: the legitimate path must now be refused — a guard that
# refuses everything is not a guard either.
awk '
    /^[[:space:]]*"\$TMPDIR_ABS"\/\*\)[[:space:]]*$/ { skip = 1; next }
    skip == 1 && /^[[:space:]]*;;[[:space:]]*$/ { skip = 0; next }
    skip == 0 { print }
' "$BUILDER" > "$MUT_WALL"
# shellcheck disable=SC2016  # the literal arm is the whole point
if grep -q '"\$TMPDIR_ABS"/\*)' "$MUT_WALL"; then
    bad "the wall mutation did not apply: the accept arm is still in the copy"
else
    ok
fi
run_guard "$MUT_WALL" "v1.0.0" "$PROBE_TMP/accept-probe"
if [ "$RC" -eq 2 ] && printf '%s' "$OUT" | grep -q 'must be under a temporary directory' && [ -z "$REQUESTS" ]; then
    ok
else
    bad "with no accept arm, the legitimate path must be refused (rc=$RC, requests='$REQUESTS')"
fi

# ---------------------------------------------------------------------------
# 4. A REAL BUILD: four bundles + SHA256SUMS.deploy, exact manifests, no
#    credential literals. This run leaves the barrier: it needs the real
#    toolchain, and its only delete target is $DIST under the scratch.
# ---------------------------------------------------------------------------
if ! command -v go > /dev/null 2>&1; then
    printf 'FAIL: go is not in PATH; the end-to-end build section cannot run\n' >&2
    exit 1
fi
VERSION=v0.0.0-m531-test
DIST="$SCRATCH/dist"
assert_rc 0 "the real build must succeed" env TMPDIR="$(dirname "$SCRATCH_PHYS")" "$BASH_PROG" "$BUILDER" "$VERSION" "$DIST"
if printf '%s' "$OUT" | grep -q 'release hygiene gate: 2 binaries checked'; then
    ok
else
    bad "the build output must report the hygiene gate checking exactly 2 binaries; got:
$OUT"
fi

for role in member anchor; do
    for arch in amd64 arm64; do
        assert_true "bundle cmesh-deploy-$role-$VERSION-linux-$arch.tar.gz must exist" \
            [ -f "$DIST/cmesh-deploy-$role-$VERSION-linux-$arch.tar.gz" ]
    done
done

bin_count=0
for _ in "$DIST/bin"/*; do
    bin_count=$((bin_count + 1))
done
if [ "$bin_count" -eq 2 ]; then
    ok
else
    bad "expected exactly 2 binaries in dist/bin, found $bin_count"
fi

assert_true "SHA256SUMS.deploy must exist" [ -f "$DIST/SHA256SUMS.deploy" ]
lines=$(wc -l < "$DIST/SHA256SUMS.deploy" | tr -d ' ')
if [ "$lines" = "4" ]; then
    ok
else
    bad "SHA256SUMS.deploy must have 4 lines, has $lines"
fi
if [ "$(sed 's/^.*  //' "$DIST/SHA256SUMS.deploy")" = "$(sed 's/^.*  //' "$DIST/SHA256SUMS.deploy" | sort)" ]; then
    ok
else
    bad "SHA256SUMS.deploy names are not sorted"
fi
if command -v sha256sum > /dev/null 2>&1; then
    if (cd "$DIST" && sha256sum -c SHA256SUMS.deploy > /dev/null 2>&1); then
        ok
    else
        bad "sha256sum -c SHA256SUMS.deploy failed"
    fi
else
    if (cd "$DIST" && shasum -a 256 -c SHA256SUMS.deploy > /dev/null 2>&1); then
        ok
    else
        bad "shasum -c SHA256SUMS.deploy failed"
    fi
fi

# Extract one bundle per role and check the exact manifest.
X="$SCRATCH/x"
mkdir -p "$X"
tar -xzf "$DIST/cmesh-deploy-member-$VERSION-linux-amd64.tar.gz" -C "$X"
tar -xzf "$DIST/cmesh-deploy-anchor-$VERSION-linux-amd64.tar.gz" -C "$X"
MEMBER_DIR="$X/cmesh-deploy-member-$VERSION-linux-amd64.d"
ANCHOR_DIR="$X/cmesh-deploy-anchor-$VERSION-linux-amd64.d"
top_entry=$(tar -tzf "$DIST/cmesh-deploy-member-$VERSION-linux-amd64.tar.gz" | head -n 1)
case "$top_entry" in
    "cmesh-deploy-member-$VERSION-linux-amd64.d/"*) ok ;;
    *) bad "the member archive must extract to its own .d directory (first entry: '$top_entry')" ;;
esac
member_found=''
for f in "$MEMBER_DIR"/*; do
    member_found="$member_found${f##*/} "
done
if [ "$member_found" = "LICENSE README-deploy.txt cmesh cmesh-member.service install-deploy.sh " ]; then
    ok
else
    bad "member bundle manifest is wrong: '$member_found'"
fi
anchor_found=''
for f in "$ANCHOR_DIR"/*; do
    anchor_found="$anchor_found${f##*/} "
done
if [ "$anchor_found" = "LICENSE README-deploy.txt cmesh cmesh-discovery.service install-deploy.sh " ]; then
    ok
else
    bad "anchor bundle manifest is wrong: '$anchor_found'"
fi
assert_true "the extracted member bundle must carry an executable binary" [ -x "$MEMBER_DIR/cmesh" ]
assert_true "the extracted member bundle must carry an executable installer" [ -x "$MEMBER_DIR/install-deploy.sh" ]
assert_true "the extracted member bundle must carry the AGPL license text" grep -q "GNU AFFERO GENERAL PUBLIC LICENSE" "$MEMBER_DIR/LICENSE"
assert_true "the extracted anchor bundle must carry the AGPL license text" grep -q "GNU AFFERO GENERAL PUBLIC LICENSE" "$ANCHOR_DIR/LICENSE"

# NO credential literals in the extracted bundles. The text files only:
# the cmesh BINARY is never scanned — the Go string table places the
# format's `cmesh1.` prefix next to unrelated flag names, and a scan of
# the binary matches that adjacency (measured on this build); a real
# credential cannot be inside the binary anyway, and the text files are
# where one could ride in.
for d in "$MEMBER_DIR" "$ANCHOR_DIR"; do
    if grep -E -e 'cmesh1\.[A-Za-z0-9_-]{16,}' -e 'BEGIN [A-Z ]*PRIVATE KEY' \
        "$d/install-deploy.sh" "$d/README-deploy.txt" "$d"/*.service > /dev/null 2>&1; then
        bad "a credential-shaped literal is present in the text files of $d"
    else
        ok
    fi
done

# ---------------------------------------------------------------------------
# 5. UNIT TEMPLATE CONTENT.
# ---------------------------------------------------------------------------
MEMBER_UNIT="$TEMPLATES/cmesh-member.service"
ANCHOR_UNIT="$TEMPLATES/cmesh-discovery.service"

assert_grep "$MEMBER_UNIT" 'ExecStart=/usr/local/bin/cmesh join --state /var/lib/cmesh-member --cred-file /var/lib/cmesh-member/cred.txt' \
    "member ExecStart must join with the fixed state dir and the credential slot"
assert_grep "$MEMBER_UNIT" 'Restart=on-failure' "member unit must restart on failure"
assert_grep "$MEMBER_UNIT" 'RestartSec=5s' "member unit must pace restarts"
assert_grep "$MEMBER_UNIT" 'StateDirectory=cmesh-member' "member unit must own its own state directory"
assert_grep "$MEMBER_UNIT" 'StateDirectoryMode=0700' "member state directory must be 0700"
assert_grep "$MEMBER_UNIT" 'WantedBy=multi-user.target' "member unit must be installable"

# The start limit lives in [Unit]: under [Service] systemd ignores it.
sl=$(grep -n '^StartLimitIntervalSec=' "$MEMBER_UNIT" | cut -d: -f1)
svc=$(grep -n '^\[Service\]' "$MEMBER_UNIT" | cut -d: -f1)
if [ -n "$sl" ] && [ -n "$svc" ] && [ "$sl" -lt "$svc" ]; then
    ok
else
    bad "member StartLimitIntervalSec must appear before [Service] (a [Service] placement is silently ignored)"
fi

# Minimal shape: no LoadCredential, no EnvironmentFile, no trunk flags —
# the credential is a plain slot file named on the ExecStart. Comments
# may MENTION relay-trunk (they explain what the minimal shape leaves
# out), so the trunk check reads the ExecStart lines only.
assert_absent "$MEMBER_UNIT" 'LoadCredential=' "member unit must not use LoadCredential"
assert_absent "$MEMBER_UNIT" 'EnvironmentFile=' "member unit must not need an environment file"
if grep '^ExecStart=' "$MEMBER_UNIT" | grep -qF 'relay-trunk'; then
    bad "member ExecStart must be the outbound-only minimal shape (no --relay-trunk)"
else
    ok
fi

assert_grep "$ANCHOR_UNIT" 'ExecStart=/usr/local/bin/cmesh serve-discovery' "anchor ExecStart must serve discovery"
# shellcheck disable=SC2016  # the ${...} placeholders are systemd syntax, not shell
assert_grep "$ANCHOR_UNIT" '--panel-token-file ${CREDENTIALS_DIRECTORY}/panel-token' \
    "anchor ExecStart must read the panel token from the systemd credential"
assert_grep "$ANCHOR_UNIT" 'LoadCredential=panel-token:/etc/cmesh/panel-token' "anchor panel token must come via LoadCredential"
assert_grep "$ANCHOR_UNIT" 'EnvironmentFile=/etc/cmesh/discovery.env' "anchor must require its environment file"
assert_grep "$ANCHOR_UNIT" 'Restart=on-failure' "anchor unit must restart on failure"
assert_grep "$ANCHOR_UNIT" 'StateDirectory=cmesh' "anchor unit must own /var/lib/cmesh"

# The shipped archives carry the SAME unit content as the templates.
assert_true "the shipped member unit must equal the template" \
    cmp -s "$TEMPLATES/cmesh-member.service" "$MEMBER_DIR/cmesh-member.service"
assert_true "the shipped anchor unit must equal the template" \
    cmp -s "$TEMPLATES/cmesh-discovery.service" "$ANCHOR_DIR/cmesh-discovery.service"

# ---------------------------------------------------------------------------
# 6. INSTALL-DEPLOY.SH — exercised from a synthetic bundle (a stub
#    binary; the installer never executes the binary it installs).
# ---------------------------------------------------------------------------
FAKE="$SCRATCH/fake-bundle.d"
mkdir -p "$FAKE"
printf '#!/bin/sh\necho cmesh-fake-binary\n' > "$FAKE/cmesh"
chmod 0755 "$FAKE/cmesh"
cp "$TEMPLATES/install-deploy.sh" "$FAKE/install-deploy.sh"
cp "$TEMPLATES/README-member.txt" "$FAKE/README-deploy.txt"
cp "$TEMPLATES/cmesh-member.service" "$FAKE/cmesh-member.service"

assert_rc 0 "--help must exit 0" "$BASH_PROG" "$FAKE/install-deploy.sh" --help
if printf '%s' "$OUT" | grep -q 'usage:'; then
    ok
else
    bad "--help must print a usage block"
fi
assert_rc 2 "an unknown argument must exit 2" "$BASH_PROG" "$FAKE/install-deploy.sh" --bogus
assert_rc 2 "a relative PREFIX must be refused" env PREFIX=relative/bin "$BASH_PROG" "$FAKE/install-deploy.sh"

# 6a. DESTDIR staging: everything lands under the fake root, nothing
#     outside it, and the credential slots are not consulted.
ROOT1="$SCRATCH/root1"
UNITDIR_DEFAULT=/etc/systemd/system
assert_rc 0 "DESTDIR staging must succeed" \
    env DESTDIR="$ROOT1" "$BASH_PROG" "$FAKE/install-deploy.sh" --with-unit
assert_true "DESTDIR: binary staged at bin/" [ -x "$ROOT1/usr/local/bin/cmesh" ]
assert_true "DESTDIR: staged binary equals the bundle binary" \
    cmp -s "$FAKE/cmesh" "$ROOT1/usr/local/bin/cmesh"
assert_true "DESTDIR: unit template staged at the unit dir" \
    [ -f "$ROOT1$UNITDIR_DEFAULT/cmesh-member.service" ]
assert_true "DESTDIR: the staged unit file must not be executable" [ ! -x "$ROOT1$UNITDIR_DEFAULT/cmesh-member.service" ]
assert_true "DESTDIR: README staged under share/doc/cmesh" \
    [ -f "$ROOT1/usr/local/share/doc/cmesh/README-deploy.txt" ]
assert_true "DESTDIR: staged unit equals the bundle unit" \
    cmp -s "$FAKE/cmesh-member.service" "$ROOT1$UNITDIR_DEFAULT/cmesh-member.service"
if printf '%s' "$OUT" | grep -q 'DESTDIR staging run'; then
    ok
else
    bad "DESTDIR staging must say what it skipped"
fi
if printf '%s' "$OUT" | grep -q 'credential is missing'; then
    bad "DESTDIR staging must not consult the live credential slots"
else
    ok
fi

# 6b. A custom PREFIX rewrites the installed unit's ExecStart binary path.
ROOT2="$SCRATCH/root2"
P2="$SCRATCH/prefix2"
assert_rc 0 "DESTDIR staging with a custom PREFIX must succeed" \
    env DESTDIR="$ROOT2" PREFIX="$P2" "$BASH_PROG" "$FAKE/install-deploy.sh" --with-unit
assert_grep "$ROOT2$UNITDIR_DEFAULT/cmesh-member.service" "ExecStart=$P2/bin/cmesh join" \
    "the installed unit must point at the custom prefix"
assert_absent "$ROOT2$UNITDIR_DEFAULT/cmesh-member.service" 'ExecStart=/usr/local/bin/cmesh' \
    "the installed unit must not keep the default binary path"
assert_grep "$ROOT2$UNITDIR_DEFAULT/cmesh-member.service" '--cred-file /var/lib/cmesh-member/cred.txt' \
    "the PREFIX rewrite must not touch the credential slot"
assert_true "the custom-prefix binary must land at DESTDIR+PREFIX/bin" \
    cmp -s "$FAKE/cmesh" "$ROOT2$P2/bin/cmesh"
assert_true "the PREFIX rewrite must never touch the bundle's own unit file" \
    cmp -s "$TEMPLATES/cmesh-member.service" "$FAKE/cmesh-member.service"

# 6c. No systemd on the host: a skip notice and the missing-credential
#     guidance, exit 0. The slot is missing on every test host; the test
#     says so rather than assume.
P3="$SCRATCH/prefix3"
UNITDIR3="$SCRATCH/unitdir3"
if [ -s /var/lib/cmesh-member/cred.txt ]; then slot_on_host=yes; else slot_on_host=no; fi
assert_rc 0 "a real install without systemd must be a skip, not an error" \
    env PREFIX="$P3" CMESH_UNIT_DIR="$UNITDIR3" CMESH_SKIP_SYSTEMD=1 "$BASH_PROG" "$FAKE/install-deploy.sh" --with-unit
assert_true "the systemd-less real install must still install the binary under PREFIX" [ -x "$P3/bin/cmesh" ]
assert_true "the systemd-less real install must still install the unit file" [ -f "$UNITDIR3/cmesh-member.service" ]
if printf '%s' "$OUT" | grep -q 'skipping daemon-reload/enable'; then
    ok
else
    bad "the systemd-less run must print an explicit skip notice"
fi
if [ "$slot_on_host" = no ]; then
    if printf '%s' "$OUT" | grep -qF '/var/lib/cmesh-member/cred.txt' \
        && printf '%s' "$OUT" | grep -qF 'systemctl start cmesh-member.service'; then
        ok
    else
        bad "a missing credential must print the slot path and the start command"
    fi
fi

# 6d. systemd present (a stub systemctl): daemon-reload, enable WITHOUT
#     --now while the slot is empty, guidance printed. The stub records
#     every call.
STUBCTL="$SCRATCH/stub-systemctl"
STUBLOG="$SCRATCH/stub-systemctl.log"
mkdir -p "$STUBCTL" "$SCRATCH/run"
: > "$STUBLOG"
cat > "$STUBCTL/systemctl" <<STUB_EOF
#!/bin/sh
printf '%s\n' "\$*" >> "$STUBLOG"
exit 0
STUB_EOF
chmod 0755 "$STUBCTL/systemctl"
if env PATH="$STUBCTL:$PATH" "$BASH_PROG" -c 'command -v systemctl' 2>/dev/null | grep -q "^$STUBCTL/systemctl$"; then
    ok
else
    bad "the stub systemctl is not first on the stub PATH; the fake-systemd run would be meaningless"
fi
P4="$SCRATCH/prefix4"
UNITDIR4="$SCRATCH/unitdir4"
assert_rc 0 "the fake-systemd install must succeed" \
    env PATH="$STUBCTL:$PATH" CMESH_SYSTEMD_ROOT="$SCRATCH/run" \
    PREFIX="$P4" CMESH_UNIT_DIR="$UNITDIR4" \
    "$BASH_PROG" "$FAKE/install-deploy.sh" --with-unit
if grep -qx 'daemon-reload' "$STUBLOG"; then
    ok
else
    bad "the fake-systemd run must daemon-reload (stub log: $(tr '\n' ';' < "$STUBLOG"))"
fi
if [ "$slot_on_host" = no ]; then
    if grep -qx 'enable cmesh-member.service' "$STUBLOG"; then
        ok
    else
        bad "with the slot empty the unit must be enabled WITHOUT --now (stub log: $(tr '\n' ';' < "$STUBLOG"))"
    fi
    if grep -q -- '--now' "$STUBLOG"; then
        bad "starting with an empty credential slot must not happen (stub log: $(tr '\n' ';' < "$STUBLOG"))"
    else
        ok
    fi
    if printf '%s' "$OUT" | grep -qF '/var/lib/cmesh-member/cred.txt'; then
        ok
    else
        bad "the fake-systemd run with an empty slot must print the credential guidance"
    fi
fi

# 6e. Anchor bundle: the two slots must both be named by the guidance.
FAKEA="$SCRATCH/fake-anchor.d"
mkdir -p "$FAKEA"
cp "$FAKE/cmesh" "$FAKEA/cmesh"
cp "$TEMPLATES/install-deploy.sh" "$FAKEA/install-deploy.sh"
cp "$TEMPLATES/README-anchor.txt" "$FAKEA/README-deploy.txt"
cp "$TEMPLATES/cmesh-discovery.service" "$FAKEA/cmesh-discovery.service"
PA="$SCRATCH/prefix-anchor"
UNITDIRA="$SCRATCH/unitdir-anchor"
assert_rc 0 "the anchor systemd-less install must be a skip, not an error" \
    env PREFIX="$PA" CMESH_UNIT_DIR="$UNITDIRA" CMESH_SKIP_SYSTEMD=1 "$BASH_PROG" "$FAKEA/install-deploy.sh" --with-unit
if printf '%s' "$OUT" | grep -qF '/etc/cmesh/discovery.env' && printf '%s' "$OUT" | grep -qF '/etc/cmesh/panel-token'; then
    ok
else
    bad "the anchor guidance must name BOTH slots (discovery.env and panel-token)"
fi

# 6f. Bundle integrity: a missing or duplicated unit must refuse to install.
BROKEN="$SCRATCH/broken.d"
cp -R "$FAKE" "$BROKEN"
rm "$BROKEN/cmesh-member.service"
assert_rc 1 "a bundle without its unit must refuse to install" "$BASH_PROG" "$BROKEN/install-deploy.sh"
DUPE="$SCRATCH/dupe.d"
cp -R "$FAKE" "$DUPE"
cp "$DUPE/cmesh-member.service" "$DUPE/cmesh-other.service"
assert_rc 1 "a bundle with two units must refuse to install" "$BASH_PROG" "$DUPE/install-deploy.sh"
NOBIN="$SCRATCH/nobin.d"
cp -R "$FAKE" "$NOBIN"
rm "$NOBIN/cmesh"
assert_rc 1 "a bundle without its binary must refuse to install" "$BASH_PROG" "$NOBIN/install-deploy.sh"

# 6g. The real extracted bundle installs from itself (self-containment):
#     DESTDIR staging straight out of the tarball.
REALROOT="$SCRATCH/realroot"
assert_rc 0 "the real extracted bundle must stage under DESTDIR" \
    env DESTDIR="$REALROOT" "$BASH_PROG" "$MEMBER_DIR/install-deploy.sh" --with-unit
assert_true "the real bundle's installer staged the binary" [ -x "$REALROOT/usr/local/bin/cmesh" ]
assert_true "the real bundle's installer staged the unit" [ -f "$REALROOT$UNITDIR_DEFAULT/cmesh-member.service" ]

# ---------------------------------------------------------------------------
# SUMMARY
# ---------------------------------------------------------------------------
if [ "$FAIL" -gt 0 ]; then
    printf 'packaging deploy-bundle tests: %d FAILED, %d passed\n' "$FAIL" "$PASS" >&2
    exit 1
fi
printf 'packaging deploy-bundle tests: ok (%d checks: every guard call ran under the stub-PATH barrier, refusals logged no delete, red-checks reached the delete line, 4 bundles + SHA256SUMS.deploy built and verified, unit templates carry the load-bearing lines, DESTDIR/PREFIX/skip/stub-systemd behaviour asserted, no credential literal in any bundle)\n' "$PASS"
