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
