#!/usr/bin/env bash
# Offline regression tests for packaging/build-release.sh.
#
# WHAT THIS PROVES.
#   The release builder deletes its output directory with `rm -rf`, so the
#   directory it is given MUST be a scratch directory and nothing else. The
#   guard is a WHITELIST: the output directory must be under a temporary
#   directory, and everything else is refused.
#
#   The paths are compared PHYSICALLY. On macOS /tmp is a symlink to
#   /private/tmp and /etc to /private/etc, so a string comparison against
#   the symbolic name misses the directory it names. Both sides of the
#   builder's comparison are resolved with `pwd -P`, and these cases run
#   against the real filesystem, so that resolution is exercised for real.
#
# HOW IT PROVES THAT WITHOUT BEING ABLE TO DELETE ANYTHING.
#   On 2026-12-02 and 2026-12-03 this test handed the builder real system
#   paths (/Users, the home directory, /etc) with the real `rm` one line
#   behind the guard. Twice the guard was not what the test assumed, and
#   `rm -rf /Users` ran on a live machine.
#
#   The builder is therefore no longer allowed to reach a real `rm`,
#   whatever its guard does. It runs with an environment that contains
#   exactly this and nothing inherited:
#
#     - a PATH holding an `rm` that is not rm (it appends the request to a
#       log and exits 127), the three read-only commands the builder needs
#       before its decision (dirname, basename, grep), and nothing else;
#     - the log's path, and a TMPDIR.
#
#   The decision itself is made for real; only the delete is replaced by a
#   written-down request. A refusal is "exit 2, the refusal message, and no
#   delete request in the log".
#
#   Because nothing can be deleted here, the red-check that caused the
#   second incident is safe to run on every build. The whitelist is removed
#   from a COPY of the builder, and every load-bearing case must then reach
#   the delete line (logged, not executed). A second copy has only its
#   accept arm removed, and must refuse the legitimate path: a guard that
#   refuses everything is a wall.
#
# THE ORDER IS THE SAFETY.
#   1. The builder is READ, not run. Anything a stub PATH cannot intercept
#      (a delete that is not a bare rm, a command by absolute path, an
#      assigned PATH, eval, a file written by redirection) stops the test
#      before a single invocation.
#   2. The barrier is proven on a harmless probe directory before any real
#      path is handed over.
set -eu

ROOT=$(cd -- "$(dirname "$0")/.." && pwd)
BUILDER="$ROOT/packaging/build-release.sh"

# The Go test passes its own scratch directory and removes it itself, so
# this test about a destructive delete needs no delete of its own. Run by
# hand, it makes one and removes that one on exit.
SCRATCH=${CMESH_BUILD_TEST_SCRATCH:-}
if [ -z "$SCRATCH" ]; then
    SCRATCH=$(mktemp -d)
    trap '[ -n "$SCRATCH" ] && rm -rf "$SCRATCH" 2>/dev/null || true' EXIT INT TERM
fi
mkdir -p "$SCRATCH"

BASH_PROG=$(command -v bash || true)
[ -n "$BASH_PROG" ] || { printf 'bash is not in PATH\n' >&2; exit 1; }

refuse_to_run() {
    printf 'REFUSING TO RUN: %s\n' "$1" >&2
    printf 'Nothing was run. The refusal cases hand the builder real system paths, and they are\n' >&2
    printf 'safe only while the builder deletes with a bare rm behind its whitelist.\n' >&2
    exit 1
}

# ---------------------------------------------------------------------------
# 1. READ THE BUILDER. No invocation until this passes.
# ---------------------------------------------------------------------------
grep -q 'must be under a temporary directory' "$BUILDER" || \
    refuse_to_run "the builder ($BUILDER) no longer carries its output-directory whitelist."

grep -q '^rm -rf "\$OUT_ABS"$' "$BUILDER" || \
    refuse_to_run 'the builder no longer deletes with the single line rm -rf "$OUT_ABS"; the stub PATH only covers a bare rm.'

# redirs returns the line with its quoted strings and ${...} groups removed,
# so that a ">" left in the result is a redirection and not a character in a
# message (the usage text says "<version> <outdir>", and that is not a
# redirection). To stderr, to /dev/null and descriptor duplication are not
# file writes and are removed as well.
doubts=$(awk '
    function redirs(line,    out, depth, in_dq, n, i, c, d, j) {
        out = ""; depth = 0; in_dq = 0
        n = length(line)
        for (i = 1; i <= n; i++) {
            c = substr(line, i, 1)
            d = substr(line, i, 2)
            if (in_dq) {
                if (c == "\\") { i++; continue }
                if (c == "\"") in_dq = 0
                else if (d == "${") { depth++; i++ }
                continue
            }
            if (c == "\"") { in_dq = 1; continue }
            if (c == "\047") {
                j = index(substr(line, i + 1), "\047")
                if (j == 0) break
                i += j
                continue
            }
            if (d == "${") { depth++; i++; continue }
            if (depth > 0) { if (c == "}") depth--; continue }
            out = out c
        }
        gsub(/>&2|>&1|2>\/dev\/null|>\/dev\/null/, "", out)
        return out
    }
    /^[[:space:]]*#/ { next }
    /^[[:space:]]*(export[[:space:]]+)?PATH[[:space:]]*=/ { print "line " NR " assigns PATH"; next }
    /^[[:space:]]*(eval|source)[[:space:]]/ || /[;&|][[:space:]]*(eval|source)[[:space:]]/ {
        print "line " NR " uses eval or source"; next }
    /^[[:space:]]*(command|builtin)[[:space:]]+[a-z]/ || /[;&|][[:space:]]*(command|builtin)[[:space:]]+[a-z]/ {
        print "line " NR " runs a command through command or builtin"; next }
    /(\/usr\/bin\/|\/usr\/sbin\/|\/bin\/|\/sbin\/|\/opt\/)[A-Za-z0-9_.-]+([[:space:]]|$)/ {
        print "line " NR " calls a command by absolute path"; next }
    { if (redirs($0) ~ />/) print "line " NR " writes a file by redirection" }
' "$BUILDER")
[ -z "$doubts" ] || refuse_to_run "the builder does something a stub PATH cannot intercept:
$doubts"

# ---------------------------------------------------------------------------
# THE BARRIER. `with_stub <tmpdir> <command...>` runs one command with the
# stub PATH and nothing inherited: no exported function named rm, no startup
# file, nothing that could put a real rm back in reach.
# ---------------------------------------------------------------------------
STUB="$SCRATCH/stub"
LOG="$SCRATCH/delete-requests.log"
mkdir -p "$STUB"
: > "$LOG"
for c in dirname basename grep; do
    for cand in /usr/bin/$c /bin/$c; do
        if [ -f "$cand" ] && [ -x "$cand" ]; then ln -sf "$cand" "$STUB/$c"; break; fi
    done
    [ -e "$STUB/$c" ] || { printf 'no read-only %s found for the stub PATH\n' "$c" >&2; exit 1; }
done
cat > "$STUB/rm" <<'STUB_RM'
#!/bin/sh
# Not rm: it writes down what it was asked to delete, and deletes nothing.
printf '%s\n' "rm $*" >> "$CMESH_DELETE_LOG"
exit 127
STUB_RM
chmod +x "$STUB/rm"

INHERITED_TMPDIR=${TMPDIR:-/tmp}

with_stub() {
    tmp=$1
    shift
    env -i PATH="$STUB" CMESH_DELETE_LOG="$LOG" TMPDIR="$tmp" "$@"
}

# ---------------------------------------------------------------------------
# 2. PROVE THE BARRIER on a harmless probe before trusting it with a real
#    path. If the probe is gone afterwards, the test stops here.
# ---------------------------------------------------------------------------
PROBE="$SCRATCH/probe"
mkdir -p "$PROBE"
printf 'still here\n' > "$PROBE/file"
: > "$LOG"
set +e
with_stub "$INHERITED_TMPDIR" "$BASH_PROG" -c 'rm -rf "$1"' rm "$PROBE" >/dev/null 2>&1
set -e
requests=$(cat "$LOG" 2>/dev/null || true)
if [ ! -f "$PROBE/file" ] || [ "$requests" != "rm -rf $PROBE" ]; then
    printf 'the stub rm did not intercept the delete of a harmless probe directory\n' >&2
    printf '  (delete requests logged: "%s"; probe file still present: %s)\n' \
        "$requests" "$([ -f "$PROBE/file" ] && echo yes || echo no)" >&2
    printf 'The barrier is not airtight, so no real path will be handed to the builder.\n' >&2
    exit 1
fi

# ---------------------------------------------------------------------------
# THE RUNNER and the two checks. RC / OUTPUT / REQUESTS are set by
# run_builder and read by the checks.
# ---------------------------------------------------------------------------
RC=0
OUTPUT=''
REQUESTS=''

run_builder() {
    builder=$1
    target=$2
    tmp=${3:-$INHERITED_TMPDIR}
    : > "$LOG"
    set +e
    OUTPUT=$(with_stub "$tmp" "$BASH_PROG" "$builder" v1.0.0-rc4 "$target" 2>&1)
    RC=$?
    set -e
    REQUESTS=$(cat "$LOG" 2>/dev/null || true)
}

# check_refusal <builder> <what> <target> [<fragment of the refusal message>]
# Returns 0 when the builder refused and never reached its delete line.
# Prints why and returns 1 otherwise.
check_refusal() {
    builder=$1
    what=$2
    target=$3
    want=${4:-must be under a temporary directory}
    run_builder "$builder" "$target"
    if [ -n "$REQUESTS" ]; then
        printf 'the builder reached its delete line for %s (%s): %s\n' "$what" "$target" "$REQUESTS"
        return 1
    fi
    if [ "$RC" -ne 2 ]; then
        printf 'the builder exited %s for %s (%s); a refusal exits 2:\n%s\n' "$RC" "$what" "$target" "$OUTPUT"
        return 1
    fi
    case "$OUTPUT" in
        *"$want"*) return 0 ;;
    esac
    printf 'the builder refused %s (%s), but not with "%s":\n%s\n' "$what" "$target" "$want" "$OUTPUT"
    return 1
}

# check_legit <builder> <scratch tmpdir>
# Returns 0 when the builder did NOT refuse <tmpdir>/release-out and walked
# on to its delete line with exactly that path.
check_legit() {
    builder=$1
    tmp=$2
    run_builder "$builder" "$tmp/release-out" "$tmp"
    physical=$(cd "$tmp" && pwd -P)
    if [ "$RC" -eq 2 ]; then
        printf 'the builder refused the legitimate path %s/release-out; a guard that refuses everything is a wall:\n%s\n' "$physical" "$OUTPUT"
        return 1
    fi
    if [ "$REQUESTS" != "rm -rf $physical/release-out" ]; then
        printf 'the builder did not walk on to its delete line with the scratch path\n' >&2
        printf '  (rc=%s; delete requests: "%s"; want "rm -rf %s/release-out"):\n%s\n' "$RC" "$REQUESTS" "$physical" "$OUTPUT" >&2
        return 1
    fi
    return 0
}

# ---------------------------------------------------------------------------
# 3. THE REAL BUILDER: every one of these is refused, and none of them
#    produces a delete request. The first two are the shape of the incident.
# ---------------------------------------------------------------------------
refused=0
refuse() {
    if ! check_refusal "$BUILDER" "$@"; then exit 1; fi
    refused=$((refused + 1))
}

refuse "a top-level user directory" "/Users"
refuse "the real home directory" "$HOME"
refuse "a directory inside the real home" "$HOME/src"
refuse "the current directory" "."
refuse "the parent directory" ".."
refuse "the root" "/"
refuse "a tilde" "~"
refuse "etc, symbolic" "/etc"
refuse "etc, physical" "/private/etc" "refusing to build"
refuse "usr" "/usr"
refuse "var" "/var"
refuse "home" "/home"
refuse "the system volume" "/System"
refuse "the temporary directory itself" "$INHERITED_TMPDIR" "is the temporary directory itself"
# /tmp is a temporary directory, but not the one in use: on macOS it is a
# symlink to /private/tmp while TMPDIR is under /var/folders. Where /tmp IS
# the directory in use, the case above already covers it.
if [ "$(cd /tmp 2>/dev/null && pwd -P || true)" != "$(cd "$INHERITED_TMPDIR" 2>/dev/null && pwd -P || true)" ]; then
    refuse "/tmp, a temporary directory but not the one in use" "/tmp"
fi

# ---------------------------------------------------------------------------
# 4. THE OTHER HALF: the legitimate path is not refused. The builder walks
#    on to its delete line with the scratch path and nothing else.
# ---------------------------------------------------------------------------
LEGIT_TMP="$SCRATCH/tmp"
mkdir -p "$LEGIT_TMP"
check_legit "$BUILDER" "$LEGIT_TMP" || exit 1

# ---------------------------------------------------------------------------
# 5. TWO MUTATIONS of a COPY, both under the same barrier. A test that
#    cannot go red is decoration.
# ---------------------------------------------------------------------------

# 5a. No whitelist: every load-bearing case must now reach the delete line.
#     That is the guard being what refuses, and check_refusal being able to
#     say so.
NOGUARD="$SCRATCH/noguard/build-release.sh"
mkdir -p "$SCRATCH/noguard"
awk '
    /^case "\$OUT_ABS" in$/ { skip = 1; next }
    skip == 1 && /^esac$/ { skip = 0; next }
    skip == 0 { print }
' "$BUILDER" > "$NOGUARD"
if grep -q '^case "\$OUT_ABS" in$' "$NOGUARD"; then
    printf 'the mutation did not apply: the whitelist is still in the copy\n' >&2
    exit 1
fi
grep -q '^rm -rf "\$OUT_ABS"$' "$NOGUARD" || {
    printf 'the mutation removed the delete line as well; there is nothing left to observe\n' >&2
    exit 1
}

# Absolute targets only: the copy lives in the scratch directory, and the
# builder's first line cds to its own repository root, so a relative target
# would name something other than what the real builder would name.
reached=0
load_bearing() {
    what=$1
    target=$2
    resolved=$(cd "$target" 2>/dev/null && pwd -P 2>/dev/null || true)
    [ -n "$resolved" ] || \
        resolved="$(cd "$(dirname "$target")" 2>/dev/null && pwd -P 2>/dev/null)/$(basename "$target")"
    if check_refusal "$NOGUARD" "$what" "$target" >"$SCRATCH/why" 2>&1; then
        printf 'WITHOUT its whitelist the builder still refused %s (%s): the copy still guards, or this path never reaches the guard\n' "$what" "$target" >&2
        exit 1
    fi
    if ! grep -qF "reached its delete line for $what ($target): rm -rf $resolved" "$SCRATCH/why"; then
        printf 'without the whitelist, %s (%s) failed for the wrong reason; wanted a delete request for %s:\n%s\n' \
            "$what" "$target" "$resolved" "$(cat "$SCRATCH/why")" >&2
        exit 1
    fi
    reached=$((reached + 1))
}

load_bearing "a top-level user directory" "/Users"
load_bearing "the real home directory" "$HOME"
load_bearing "etc, symbolic" "/etc"
load_bearing "usr" "/usr"
load_bearing "the root" "/"
load_bearing "the temporary directory itself" "$INHERITED_TMPDIR"

# 5b. No accept arm: the legitimate path must now be refused. That is
#     check_legit being able to tell a wall from a guard.
WALL="$SCRATCH/wall/build-release.sh"
WALL_TMP="$SCRATCH/wall-tmp"
mkdir -p "$SCRATCH/wall" "$WALL_TMP"
awk '
    /^[[:space:]]*"\$TMPDIR_ABS"\/\*\)[[:space:]]*$/ { skip = 1; next }
    skip == 1 && /^[[:space:]]*;;[[:space:]]*$/ { skip = 0; next }
    skip == 0 { print }
' "$BUILDER" > "$WALL"
if grep -q '"\$TMPDIR_ABS"/\*)' "$WALL"; then
    printf 'the wall mutation did not apply: the accept arm is still in the copy\n' >&2
    exit 1
fi
if check_legit "$WALL" "$WALL_TMP" >"$SCRATCH/why" 2>&1; then
    printf 'a builder with no accept arm still let the legitimate path through: the wall mutation did not take\n' >&2
    exit 1
fi
grep -qF 'refused the legitimate path' "$SCRATCH/why" || {
    printf 'the wall copy failed the legitimate path for the wrong reason:\n%s\n' "$(cat "$SCRATCH/why")" >&2
    exit 1
}

printf 'packaging build-release tests: ok (%d paths refused with no delete request; without the whitelist %d of them reach the delete line, logged and not executed; with no accept arm the legitimate path is refused)\n' \
    "$refused" "$reached"
