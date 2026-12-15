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

grep -q 'release hygiene gate' "$BUILDER" || \
    refuse_to_run 'the builder no longer carries its release hygiene gate; the post-build check is what refuses a binary built without -trimpath, with DWARF left in, with builder-absolute paths, or without the -X version stamp. (The functional proof that the gate refuses a dirty build is in build_release_guard_test.go, which runs the real toolchain.)'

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
#
# The fourth argument names the refusal message. It may also be an
# either-or list separated by " OR ": a target can be refused by different
# gates on different layouts (the same absolute path is an ancestor of the
# repository on one machine and unrelated to it on another), and pinning
# ONE message would make the test platform-dependent. The dangerous
# outcome — a refusal, never a delete request — is what is pinned; the
# list says which gates are acceptable answers.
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
    alt=${want%%" OR "*}
    while [ -n "$alt" ]; do
        case "$OUTPUT" in
            *"$alt"*) return 0 ;;
        esac
        if [ "$alt" = "$want" ]; then
            break
        fi
        want=${want#" OR "*}
        want=${want#" OR "*}
        want=${want#*" OR "}
        alt=${want%%" OR "*}
    done
    printf 'the builder refused %s (%s), but not with any of: "%s":\n%s\n' "$what" "$target" "$want" "$OUTPUT"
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

# THE RULE FOR THE RELATIVE AND REPOSITORY-SHAPED CASES.
#
# The repository fence in the builder refuses the repository itself and
# every ancestor of it BEFORE the whitelist decides, in every layout — so
# "." and ".." (which the builder resolves against the checkout it cds to)
# and the checkout's own absolute path are plain refuse cases wherever the
# repository lives. The one relative case still computed is the literal
# "~" (arguments are not tilde-expanded; it resolves to root/~), whose
# verdict still depends on where the repository lives: on a checkout under
# the temporary directory the whitelist's accept arm owes it a logged
# delete request for root/~, elsewhere a refusal.
repo_physical=$(cd "$ROOT" && pwd -P)
tmp_physical=$(cd "${TMPDIR:-/tmp}" 2>/dev/null && pwd -P || true)
[ -n "$tmp_physical" ] || tmp_physical=/private/tmp
relative_accepted=0

expect_whitelist_outcome() {
    target=$1
    resolved=$(cd "$ROOT/$target" 2>/dev/null && pwd -P 2>/dev/null) || true
    # The builder's own resolution for a path that does not exist: the
    # parent, then the last component appended. A literal "~" (arguments
    # are not tilde-expanded) resolves that way to root/~.
    if [ -z "$resolved" ]; then
        resolved="$(cd "$ROOT/$(dirname "$target")" 2>/dev/null && pwd -P 2>/dev/null)/$(basename "$target")"
    fi
    if [ -z "$resolved" ] || [ "$resolved" = "/" ]; then
        printf 'the case %s does not resolve from the repository root\n' "$target" >&2
        exit 1
    fi
    case "$resolved" in
        "$tmp_physical")
            refuse "$target, resolving to the temporary directory itself" "$target" "is the temporary directory itself"
            ;;
        "$tmp_physical"/*)
            run_builder "$BUILDER" "$target"
            if [ "$RC" -eq 2 ]; then
                printf 'the builder refused %s (it resolves to %s, under the temporary directory in use); the whitelist accepts that shape:\n%s\n' "$target" "$resolved" "$OUTPUT"
                exit 1
            fi
            if [ "$REQUESTS" != "rm -rf $resolved" ]; then
                printf 'the builder did not walk on to its delete line with the path %s resolves to\n' "$target" >&2
                printf '  (rc=%s; delete requests: "%s"; want "rm -rf %s"):\n%s\n' "$RC" "$REQUESTS" "$resolved" "$OUTPUT" >&2
                exit 1
            fi
            relative_accepted=$((relative_accepted + 1))
            ;;
        *)
            refuse "$target" "$target"
            ;;
    esac
}

# The top-level directories and the real home are refused WHEREVER they
# sit relative to the repository, but WHICH gate answers depends on the
# layout: when the checkout lives under them (macOS: $HOME=/Users), the
# repository fence's ancestor rule fires first and names the repository;
# anywhere else (Linux CI: /Users is unrelated to /home/runner/...), the
# whitelist's temporary-directory rule answers instead. Both refusals are
# rc=2 with no delete request — the dangerous outcome is what is pinned,
# the either-or list names the gates that may catch it.
refuse "a top-level user directory" "/Users" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "the real home directory" "$HOME" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "a directory inside the real home" "$HOME/src"
refuse "the current directory" "." "rm -rf would delete the repository"
refuse "the parent directory" ".." "rm -rf would delete the repository"
refuse "the repository root itself" "$ROOT" "rm -rf would delete the repository"
# The root is refused by the whitelist (the fence's ancestor pattern is
# "<absolute path>/*", which cannot match a bare "/"), so its expectation
# is the whitelist's own message.
refuse "the root" "/"
expect_whitelist_outcome "~"
refuse "etc, symbolic" "/etc" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "etc, physical" "/private/etc" "refusing to build"
refuse "usr" "/usr" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "var" "/var" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "home" "/home" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "the system volume" "/System" "rm -rf would delete the repository OR must be under a temporary directory"
refuse "the temporary directory itself" "$INHERITED_TMPDIR" "is the temporary directory itself"
# /tmp is a temporary directory, but not the one in use: on macOS it is a
# symlink to /private/tmp while TMPDIR is under /var/folders. Where /tmp IS
# the directory in use, the case above already covers it. WHICH gate
# refuses it is layout-dependent exactly as for the top-level directories:
# a checkout that itself lives under /tmp (a worktree in /tmp/cm-...) makes
# /tmp an ancestor of the repository, so the repository fence names the
# repository there, and every other layout gets the whitelist's message.
if [ "$(cd /tmp 2>/dev/null && pwd -P || true)" != "$(cd "$INHERITED_TMPDIR" 2>/dev/null && pwd -P || true)" ]; then
    refuse "/tmp, a temporary directory but not the one in use" "/tmp" "rm -rf would delete the repository OR must be under a temporary directory"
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
# load_bearing <builder> <what> <target>: with <builder>'s guard stripped,
# <target> must reach the delete line — the proof that the stripped guard
# is what refused it on the real builder. The expected request path is
# resolved the way <builder> resolves it: absolute targets as themselves,
# relative ones against <builder>'s own repository root.
load_bearing() {
    builder=$1
    what=$2
    target=$3
    brepo=$(cd "$(dirname "$builder")/.." && pwd -P)
    case "$target" in
        /*) resolved=$(cd "$target" 2>/dev/null && pwd -P 2>/dev/null || true) ;;
        *) resolved=$(cd "$brepo/$target" 2>/dev/null && pwd -P 2>/dev/null || true) ;;
    esac
    [ -n "$resolved" ] || \
        resolved="$(cd "$(dirname "$target")" 2>/dev/null && pwd -P 2>/dev/null)/$(basename "$target")"
    if check_refusal "$builder" "$what" "$target" >"$SCRATCH/why" 2>&1; then
        printf 'WITH its guard stripped the builder still refused %s (%s): the copy still guards, or this path never reaches the guard\n' "$what" "$target" >&2
        exit 1
    fi
    if ! grep -qF "reached its delete line for $what ($target): rm -rf $resolved" "$SCRATCH/why"; then
        printf 'with its guard stripped, %s (%s) failed for the wrong reason; wanted a delete request for %s:\n%s\n' \
            "$what" "$target" "$resolved" "$(cat "$SCRATCH/why")" >&2
        exit 1
    fi
    reached=$((reached + 1))
}

# The NOGUARD copy's repository lives under the scratch directory. When the
# scratch sits under $HOME (e.g. TMPDIR=/home/u/.cache/...), $HOME — and
# therefore /Users on macOS — is an ANCESTOR OF THE COPY, and the fence
# (intact in this whitelist-stripped copy) refuses those targets before the
# delete line no matter what the whitelist would have done. Those two cases
# are doubly guarded there and prove nothing through the NOGUARD copy, so
# they are skipped; the /tmp case below still carries the whitelist-only
# proof, because a copy inside $HOME is never under /tmp. (Measured: on a
# 2-core runner with TMPDIR=/home/agentuser/.hermes/cache/scratch the
# unconditional $HOME case failed "for the wrong reason"; the same layout on
# macOS fails the /Users case first.)
case "$INHERITED_TMPDIR" in
    "$HOME"|"$HOME"/*)
        : # scratch inside the home: /Users and $HOME doubly guarded, skip
        ;;
    *)
        load_bearing "$NOGUARD" "a top-level user directory" "/Users"
        load_bearing "$NOGUARD" "the real home directory" "$HOME"
        ;;
esac
load_bearing "$NOGUARD" "etc, symbolic" "/etc"
load_bearing "$NOGUARD" "usr" "/usr"
load_bearing "$NOGUARD" "the root" "/"
# The temporary directory itself is doubly guarded now: the repository
# fence refuses it for this copy (the copy's repository lives directly
# under it), and the whitelist refuses it for every layout — so with the
# whitelist stripped it still never reaches the delete line and cannot
# prove the whitelist alone. /tmp is the whitelist-only shape instead,
# wherever it is not the directory in use.
if [ "$(cd /tmp 2>/dev/null && pwd -P || true)" != "$(cd "$INHERITED_TMPDIR" 2>/dev/null && pwd -P || true)" ]; then
    load_bearing "$NOGUARD" "/tmp, a temporary directory but not the one in use" "/tmp"
fi

# 5a'. THE FENCE IS LOAD BEARING FOR THE REPOSITORY SHAPES. Strip the
#      fence from a copy (whitelist intact) and hand it "." — the copy's
#      own repository root. The whitelist accepts it, because the copy
#      lives under the temporary directory; only the fence stood between
#      that shape and the delete line, so the copy must now reach it.
NOFENCE="$SCRATCH/nofence/build-release.sh"
mkdir -p "$SCRATCH/nofence"
awk '
    /^REPO_PHYS=/ { skip = 1 }
    skip == 1 && /^esac$/ { seen++; if (seen == 2) skip = 0; next }
    skip == 1 { next }
    { print }
' "$BUILDER" > "$NOFENCE"
if grep -q 'REPO_PHYS' "$NOFENCE"; then
    printf 'the mutation did not apply: the repository fence is still in the copy\n' >&2
    exit 1
fi
load_bearing "$NOFENCE" "the repository directory itself, fence stripped" "."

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

printf 'packaging build-release tests: ok (%d paths refused with no delete request; the literal "~" resolved to %d accept-arm request(s) in this layout; with a guard stripped %d of them reach the delete line, logged and not executed; with no accept arm the legitimate path is refused)\n' \
    "$refused" "$relative_accepted" "$reached"
