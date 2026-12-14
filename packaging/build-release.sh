#!/usr/bin/env bash
# Build the release assets for a given version.
#
# The binaries are CGO-free and statically linked, so they run on any
# distribution without matching a glibc version. The version is stamped
# in, so `cmesh version` and the @info verb report the real build — the
# round-62 finding was that the published binaries reported "dev".
#
# Usage: build-release.sh <version> <outdir>
set -eu

cd "$(dirname "$0")/.."

VERSION=${1:?usage: build-release.sh <version> <outdir>}
OUT=${2:?usage: build-release.sh <version> <outdir>}
# ★ BIN is derived from OUT_ABS below, once OUT has been resolved. ★
BIN=""

# The version is interpolated into the ldflags, so it is validated before it
# is used: a version is a tag name, nothing else.
case "$VERSION" in
    v[0-9]*)
        # The rest must be tag-ish characters only.
        if printf '%s' "${VERSION#v}" | grep -qvE '^[0-9A-Za-z._+-]+$'; then
            echo "refusing to build: the version must look like a tag name (v1.2.3)" >&2
            exit 2
        fi
        ;;
    *)
        echo "refusing to build: the version must start with 'v' (v1.2.3)" >&2
        exit 2
        ;;
esac

# ★ ★ ★ THE OUTPUT DIRECTORY IS DELETED, ★ ★ ★ SO IT MUST BE A SCRATCH DIRECTORY. ★ ★ ★
#
# ★ THE FIRST VERSION OF THIS GUARD WAS A BLACKLIST, AND IT FAILED IN ★
# ★ PRACTICE. ★ It listed the directories that must not be deleted — ★
# ★ the system directories, the home directory, the current directory ★
# ★ — and `/Users` was not on the list. The blacklist was checked, ★
# ★ `rm -rf` ran, and it took entries out of a live home directory ★
# ★ before anything stopped it. ★
#
# ★ ⇒ SO THE RULE IS NOW A WHITELIST: the output directory MUST be ★
# ★ ⇒ under a temporary directory. ★ Everything else is refused, ★
# ★ ⇒ whatever it is. ★ A release build has no business writing ★
# ★ ⇒ anywhere else, so there is nothing to balance.
#
# ★ Resolve the path PHYSICALLY (`pwd -P`), so the check below sees ★
# ★ what `rm -rf` would actually delete — symlinks followed. ★
OUT_ABS="$(cd "$OUT" 2>/dev/null && pwd -P || true)"
if [ -z "$OUT_ABS" ]; then
    # The directory does not exist yet: resolve its parent instead.
    OUT_PARENT="$(cd "$(dirname "$OUT")" 2>/dev/null && pwd -P || true)"
    if [ -z "$OUT_PARENT" ]; then
        echo "refusing to build: the output directory '$OUT' does not exist and its parent cannot be resolved" >&2
        exit 2
    fi
    OUT_ABS="$OUT_PARENT/$(basename "$OUT")"
fi

# ★ ★ THE PATH IS RESOLVED PHYSICALLY, and so are the temporary ★
# ★ ★ directories it is compared against. On macOS /tmp is a symlink ★
# ★ ★ to /private/tmp — so a string comparison against "/tmp" would ★
# ★ ★ MISS the directory it names, and the check would refuse every ★
# ★ ★ legitimate build. ★ ★
TMPDIR_ABS="$(cd "${TMPDIR:-/tmp}" 2>/dev/null && pwd -P || true)"
if [ -z "$TMPDIR_ABS" ]; then
    TMPDIR_ABS="/private/tmp"
fi

# ★ THE REPOSITORY FENCE. The whitelist below accepts anything under the ★
# ★ temporary directory — and a checkout that itself lives under one (a ★
# ★ scratch worktree, a container build) then makes "." and ".." resolve ★
# ★ to the repository and its parent, shapes the whitelist would ACCEPT ★
# ★ and the delete line below would take: the whole tree, gone. So the ★
# ★ repository and every ancestor of it are refused BEFORE the whitelist ★
# ★ decides — in every layout, whatever the temporary directory is. ★
REPO_PHYS="$(pwd -P)"
case "$OUT_ABS" in
    "$REPO_PHYS")
        echo "refusing to build: '$OUT_ABS' is the repository directory itself; rm -rf would delete the repository" >&2
        exit 2
        ;;
esac
case "$REPO_PHYS/" in
    "$OUT_ABS"/*)
        echo "refusing to build: '$OUT_ABS' contains the repository ($REPO_PHYS); rm -rf would delete the repository" >&2
        exit 2
        ;;
esac

case "$OUT_ABS" in
    "$TMPDIR_ABS")
        # ★ The temporary directory ITSELF: `rm -rf` here would take ★
        # ★ every scratch file on the machine, including this build's ★
        # ★ own staging. ★
        echo "refusing to build: '$OUT_ABS' is the temporary directory itself; use a subdirectory of it" >&2
        exit 2
        ;;
    "$TMPDIR_ABS"/*)
        # ★ Under a temporary directory: the one shape this script ★
        # ★ accepts. ★
        ;;
    *)
        echo "refusing to build: the output directory must be under a temporary directory" >&2
        echo "  ('$OUT_ABS' is not; the next line of this script is \`rm -rf\` on it)" >&2
        echo "  use a directory under $TMPDIR_ABS" >&2
        exit 2
        ;;
esac

rm -rf "$OUT_ABS"
OUT="$OUT_ABS"
BIN="$OUT/bin"
mkdir -p "$BIN"

build() {
    os=$1
    arch=$2
    suffix=""
    [ "$os" = windows ] && suffix=".exe"
    echo "  compiling $os/$arch"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
        go build -trimpath -ldflags "-s -w -X github.com/muzimu217/container-mesh/internal/cli.Version=$VERSION" \
        -o "$BIN/cmesh-$VERSION-$os-$arch$suffix" ./cmd/cm
}

for arch in amd64 arm64; do
    build linux "$arch"
done
build darwin arm64
build darwin amd64
build windows amd64
build windows arm64

# ★ THE RELEASE HYGIENE GATE.
#
# The flags at the build() call above are load bearing. Without -trimpath
# every absolute path on the build machine ships inside the binary: a
# plain `go build ./cmd/cm` of this repository carries 200 strings with
# /Users/<user>/... in them, the release-flag build carries none
# (measured 2026-12-13, go1.27). The gate fails the release when any
# binary was produced without those flags.
#
# How each half is asserted (measured, go1.27):
#   -trimpath  `go version -m` records -trimpath=true; a plain build
#              records no -trimpath line at all.
#   -w         the DWARF section names (debug_info, debug_abbrev) are in
#              an unstripped binary and absent from a stripped one. (The
#              -s half has no portable probe: on Mach-O the linker keeps
#              a minimal symbol table even when stripped, so `go tool nm`
#              succeeds on a darwin binary built with -s -w.)
#   -X stamp   the version string lands in the binary's data, where a
#              byte search finds it.
#   builder    /Users/ and /home/ appear nowhere in the bytes; the
#              absolute paths a plain build embeds all start with one of
#              them on macOS and Linux.
checked=0
for bin in "$BIN"/cmesh-*; do
    name=$(basename "$bin")
    settings=$(go version -m "$bin" 2>/dev/null) || {
        echo "refusing to release: cannot read the build settings of $name" >&2
        exit 1
    }
    case "$settings" in
        *"-trimpath=true"*) ;;
        *)
            echo "refusing to release: $name was built without -trimpath; it embeds the build machine's absolute paths" >&2
            exit 1
            ;;
    esac
    if grep -aq -e debug_info -e debug_abbrev "$bin"; then
        echo "refusing to release: $name still carries DWARF sections; it was not built with -ldflags \"-s -w\"" >&2
        exit 1
    fi
    if grep -aq -e '/Users/' -e '/home/' "$bin"; then
        echo "refusing to release: $name embeds an absolute builder path" >&2
        exit 1
    fi
    if ! grep -aq -F "$VERSION" "$bin"; then
        echo "refusing to release: $name does not carry the version stamp ($VERSION); the -X ldflag did not reach the linker" >&2
        exit 1
    fi
    checked=$((checked + 1))
done
# ★ THE GATE MUST HAVE WALKED THE WHOLE BUILD LIST. The loop above ★
# ★ produces six binaries; a count of anything else means the loop ★
# ★ matched nothing (a renamed output, a build that did not happen) ★
# ★ and the release would assemble with NOTHING examined. ★
if [ "$checked" -ne 6 ]; then
    echo "refusing to release: the gate checked $checked binaries, but the build list above produces exactly 6; a missing or renamed binary is a build that was not checked" >&2
    exit 1
fi
echo "release hygiene gate: $checked binaries checked (trimpath, stripped, no builder paths, version stamp)"

echo
echo "assembling the release"
go run ./tools/mkrelease \
    --in "$BIN" \
    --out "$OUT/release" \
    --version "$VERSION" \
    --installer packaging/install.sh \
    --license LICENSE

echo
echo "release assets in $OUT/release:"
ls -la "$OUT/release"
