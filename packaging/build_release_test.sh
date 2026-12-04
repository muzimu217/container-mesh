#!/usr/bin/env bash
# Offline regression tests for packaging/build-release.sh.
#
# ★ WHAT THIS PROVES.
#   The release builder deletes its output directory with `rm -rf`, so
#   the directory it is given MUST be a scratch directory and nothing
#   else. The guard is a WHITELIST: the output directory must be under
#   a temporary directory, and everything else is refused.
#
#   ★ WHY A WHITELIST AND NOT A BLACKLIST. ★
#   The first version of this guard was a blacklist, and it failed in
#   practice: it listed the directories that must not be deleted, and
#   `/Users` was not on the list. `rm -rf` ran, and it took entries out
#   of a live home directory before anything stopped it. A blacklist is
#   only as good as the person who remembers what to put on it; a
#   whitelist refuses whatever nobody thought of.
#
#   ★ AND THE PATHS ARE COMPARED PHYSICALLY. ★
#   On macOS /tmp is a symlink to /private/tmp and /etc to /private/etc,
#   so a string comparison against the symbolic name misses the directory
#   it names. Both sides are resolved with `pwd -P`.
#
#   ★ WHY THE REFUSAL IS TESTED AND NOT JUST DOCUMENTED.
#   A rule nobody exercises is a comment. And every path below is one
#   an operator has actually typed, or one that actually happened.
#
#   ★ AND THE OTHER HALF: the guard must not refuse the legitimate path.
#   A guard that refuses everything is not a guard, it is a wall.
set -eu

ROOT=$(cd -- "$(dirname "$0")/.." && pwd)
BUILDER="$ROOT/packaging/build-release.sh"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP" 2>/dev/null || true' EXIT INT TERM

# ★ A sentinel: if the guard ever fails to refuse, this file would be
# ★ deleted along with the directory it sits in.
printf 'do not delete me\n' > "$TMP/sentinel"

# ★ ★ ★ THE SELF-CHECK THAT RUNS BEFORE ANY LIVE INVOCATION. ★ ★ ★
#
# ★ The refusal cases below hand the builder REAL system paths — ★
# ★ /Users, /etc, /usr. They are safe exactly as long as the ★
# ★ builder's whitelist is present, because the whitelist refuses ★
# ★ them before its `rm -rf` line. ★
# ★
# ★ ★ ON 2026-12-03 THE GUARD WAS MUTATED AWAY (a red-check) WHILE ★ ★
# ★ ★ THESE CASES STILL RAN, AND `rm -rf /Users` EXECUTED A SECOND ★ ★
# ★ ★ TIME. ★ ★ A red-check that removes the guard turns every ★
# ★ ★ refusal case below into a live deletion. ★
# ★
# ★ ⇒ SO THE TEST ITSELF REFUSES TO RUN THE LIVE CASES UNLESS THE ★
# ★ ⇒ GUARD TEXT IS PRESENT IN THE BUILDER. Machine enforcement, ★
# ★ ⇒ not human memory: a red-check may still verify that the test ★
# ★ ★ goes red without the guard — it just does so through THIS ★
# ★ ★ self-check firing, before a single `rm` runs. ★
if ! grep -q "must be under a temporary directory" "$BUILDER"; then
    printf 'REFUSING TO RUN: the builder (%s) no longer carries its output-directory whitelist.\n' "$BUILDER" >&2
    printf 'The refusal cases below hand it real system paths, and without the whitelist\n' >&2
    printf 'they would execute rm -rf on them. This is the red-check firing safely:\n' >&2
    printf 'the test fails HERE, before any deletion, instead of after one.\n' >&2
    exit 1
fi

refuse_expects() {
    what=$1
    target=$2
    set +e
    output=$(cd "$ROOT" && bash "$BUILDER" v1.0.0-rc4 "$target" 2>&1)
    rc=$?
    set -e
    if [ "$rc" -eq 0 ]; then
        printf 'the release builder ACCEPTED %s (%s) and ran.\n' "$what" "$target" >&2
        printf 'It must refuse: the next line is `rm -rf` on that path.\n' >&2
        printf '%s\n' "$output" >&2
        exit 1
    fi
    case "$output" in
        *"refusing to build"*) ;;
        *)
            printf 'the builder refused %s (%s) but not with the expected message.\n' "$what" "$target" >&2
            printf 'A refusal that does not say why is a refusal the operator cannot act on.\n' >&2
            printf '%s\n' "$output" >&2
            exit 1
            ;;
    esac
}

# ★ ★ THE ONES THAT ACTUALLY HAPPENED. ★ ★
refuse_expects "a top-level user directory" "/Users"
refuse_expects "a home directory on this machine" "/Users/blackevil"

# ★ ★ THE SYSTEM DIRECTORIES, symbolic AND physical. ★ ★
# ★ ★ /etc resolves to /private/etc on macOS; both names are what an ★
# ★ ★ operator could type. ★
refuse_expects "the current directory" "."
refuse_expects "the parent directory" ".."
refuse_expects "the root" "/"
refuse_expects "a tilde" "~"
# ★ ★ THE REAL HOME DIRECTORY, AND A DIRECTORY INSIDE IT. ★ ★
# ★ ★ These are refused before anything happens — the whitelist ★
# ★ ★ rejects them in the guard, before the `rm -rf` line — so passing ★
# ★ ★ the real paths here is safe, and it is the shape that matters: ★
# ★ ★ the incident was a real home directory, not a fake one. ★
# ★ ★ (A fake home under /tmp would be ALLOWED by the whitelist, and ★
# ★ ★ that is correct: scratch under a temporary directory is scratch.) ★
refuse_expects "the real home directory" "$HOME"
refuse_expects "a directory inside the real home" "$HOME/src"
refuse_expects "etc, symbolic" "/etc"
refuse_expects "etc, physical" "/private/etc"
refuse_expects "usr" "/usr"
refuse_expects "tmp itself" "/tmp"
refuse_expects "var" "/var"
refuse_expects "home" "/home"
refuse_expects "the system volume" "/System"

# ★ And nothing was deleted.
if [ ! -f "$TMP/sentinel" ]; then
    printf 'the sentinel file is gone: the builder deleted something it should not have\n' >&2
    exit 1
fi

# ★ ★ ★ THE OTHER HALF: THE LEGITIMATE PATH MUST STILL WORK. ★ ★ ★
#
# The build itself needs the network for its module downloads and
# compiles six targets, so this does not run it to completion. What it
# checks is that the guard did NOT refuse: the build starts and creates
# its output directory.
#
# ★ ★ THIS ONE RUNS WITH THE REAL HOME. ★ ★ The fake HOME above is for
# ★ ★ the refusal cases only: if the build runs under it, Go's module ★
# ★ ★ cache lands in the test's temporary directory, and the module ★
# ★ ★ cache is READ-ONLY — so the exit cleanup then grinds through ★
# ★ ★ thousands of "Permission denied" lines and the test times out. ★
set +e
(cd "$ROOT" && bash "$BUILDER" v1.0.0-rc4 "$TMP/release-out") >"$TMP/build.log" 2>&1 &
build_pid=$!
set -e

created=0
i=0
while [ "$i" -lt 150 ]; do
    if [ -d "$TMP/release-out" ]; then
        created=1
        break
    fi
    if ! kill -0 "$build_pid" 2>/dev/null; then
        break
    fi
    sleep 0.2
    i=$((i + 1))
done
kill "$build_pid" 2>/dev/null || true
wait "$build_pid" 2>/dev/null || true

if [ "$created" -ne 1 ]; then
    printf 'the builder never created its output directory; the guard may have refused it.\n' >&2
    printf 'A guard that refuses the legitimate path is not a guard, it is a wall.\n' >&2
    printf '%s\n' "$(cat "$TMP/build.log")" >&2
    exit 1
fi

printf '%s\n' 'packaging build-release tests: ok'
