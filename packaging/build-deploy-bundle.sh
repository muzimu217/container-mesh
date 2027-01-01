#!/usr/bin/env bash
# Build the deploy bundles (M5-31) for a given version.
#
# A deploy bundle is the "upload → unpack → put the credential → one
# command" artefact for a member or an anchor machine:
#
#	cmesh-deploy-member-v<version>-linux-<arch>.tar.gz
#	cmesh-deploy-anchor-v<version>-linux-<arch>.tar.gz
#
# Each archive extracts to one "<name>.d" directory holding the static
# cmesh binary, install-deploy.sh, README-deploy.txt and the role's
# systemd unit template. The release matrix (tools/mkrelease,
# CONVENTIONS.md §8 T-8.5) is NOT touched: this is a separate artefact
# family with its own SHA256SUMS.deploy — see packaging/deploy-bundle/README.md.
#
# Usage: build-deploy-bundle.sh <version> <outdir>
#
# The first wave covers linux amd64 and arm64 only.
set -eu

cd "$(dirname "$0")/.."

VERSION=${1:?usage: build-deploy-bundle.sh <version> <outdir>}
OUT=${2:?usage: build-deploy-bundle.sh <version> <outdir>}
TEMPLATES=packaging/deploy-bundle

# The version is interpolated into the ldflags and into four file names,
# so it is validated before it is used: a version is a tag name, nothing
# else. Same rule as packaging/build-release.sh.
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

# The templates must all be there before anything is compiled: a half
# bundle must fail the build, not ship.
for f in install-deploy.sh cmesh-member.service cmesh-discovery.service \
    README-member.txt README-anchor.txt; do
    if [ ! -f "$TEMPLATES/$f" ]; then
        echo "refusing to build: the template $TEMPLATES/$f is missing" >&2
        exit 2
    fi
done

# ★ ★ ★ THE OUTPUT DIRECTORY IS DELETED, ★ ★ ★ SO IT MUST BE A SCRATCH ★
# ★ DIRECTORY. ★ The guard below is packaging/build-release.sh's, kept ★
# ★ line-for-line in shape on purpose: that whitelist survived two real ★
# ★ incidents (see the full story there), and a second guard that only ★
# ★ resembles it would have to be re-proven from scratch. ★
#
# ★ Resolve the path PHYSICALLY (`pwd -P`), so the checks see what ★
# ★ `rm -rf` would actually delete — symlinks followed. ★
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

TMPDIR_ABS="$(cd "${TMPDIR:-/tmp}" 2>/dev/null && pwd -P || true)"
if [ -z "$TMPDIR_ABS" ]; then
    TMPDIR_ABS="/private/tmp"
fi

# ★ THE REPOSITORY FENCE: a checkout that itself lives under a temporary ★
# ★ directory (a scratch worktree, a container build) would otherwise ★
# ★ satisfy the whitelist below with "." — and the delete line would take ★
# ★ the repository. The fence refuses the repository and every ancestor ★
# ★ of it BEFORE the whitelist decides. ★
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
        echo "refusing to build: '$OUT_ABS' is the temporary directory itself; use a subdirectory of it" >&2
        exit 2
        ;;
    "$TMPDIR_ABS"/*)
        # Under a temporary directory: the one shape this script accepts.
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
STAGE="$OUT/stage"
mkdir -p "$BIN" "$STAGE"

build() {
    arch=$1
    echo "  compiling linux/$arch"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
        go build -trimpath -ldflags "-s -w -X github.com/muzimu217/container-mesh/internal/cli.Version=$VERSION" \
        -o "$BIN/cmesh-$VERSION-linux-$arch" ./cmd/cm
}

for arch in amd64 arm64; do
    build "$arch"
done

# ★ THE RELEASE HYGIENE GATE, same as packaging/build-release.sh. The ★
# ★ flags at the build() call above are load bearing: without -trimpath ★
# ★ the build machine's absolute paths ship inside the binary, without ★
# ★ -s -w the DWARF sections do, and without the -X stamp the binary ★
# ★ reports the wrong version. The deploy bundle carries the SAME binary ★
# ★ the release carries — it is checked the SAME way. ★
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
# The build list above produces exactly two binaries; anything else means
# the loop matched nothing it should not have, or missed one it should
# have checked.
if [ "$checked" -ne 2 ]; then
    echo "refusing to release: the gate checked $checked binaries, but the build list above produces exactly 2" >&2
    exit 1
fi
echo "release hygiene gate: $checked binaries checked (trimpath, stripped, no builder paths, version stamp)"

# ★ THE CREDENTIAL GATE. The bundle must never carry a credential — ★
# ★ the credential exists only after the OPERATOR puts it into the slot ★
# ★ install-deploy.sh names. The gate scans the staged TEXT files for a ★
# ★ real credential's shape (an encoded cmesh1. token is a long ★
# ★ base64url body after the prefix) and for a PEM private key block, ★
# ★ and refuses to pack when either appears. The text files only: the ★
# ★ binary is covered by the release hygiene gate, and the Go string ★
# ★ table places the format's `cmesh1.` prefix next to unrelated flag ★
# ★ names, which a binary scan would match (measured). ★
scan_for_credentials() {
    dir=$1
    if grep -E -e 'cmesh1\.[A-Za-z0-9_-]{16,}' -e 'BEGIN [A-Z ]*PRIVATE KEY' \
        "$dir/install-deploy.sh" "$dir/README-deploy.txt" "$dir"/*.service > /dev/null 2>&1; then
        echo "refusing to pack: a credential-shaped literal is present in $dir" >&2
        exit 1
    fi
}

# stage_and_pack assembles one bundle directory and tars it up.
stage_and_pack() {
    role=$1
    arch=$2
    name="cmesh-deploy-$role-$VERSION-linux-$arch"
    dir="$STAGE/$name.d"
    mkdir -p "$dir"
    install -m 0755 "$BIN/cmesh-$VERSION-linux-$arch" "$dir/cmesh"
    install -m 0755 "$TEMPLATES/install-deploy.sh" "$dir/install-deploy.sh"
    install -m 0644 "$TEMPLATES/README-$role.txt" "$dir/README-deploy.txt"
    # The binaries are AGPL: every redistributable bundle carries the license
    # text, the same way the release archives do.
    install -m 0644 "$REPO_PHYS/LICENSE" "$dir/LICENSE"
    case $role in
        member) install -m 0644 "$TEMPLATES/cmesh-member.service" "$dir/cmesh-member.service" ;;
        anchor) install -m 0644 "$TEMPLATES/cmesh-discovery.service" "$dir/cmesh-discovery.service" ;;
    esac
    scan_for_credentials "$dir"
    tar -czf "$OUT/$name.tar.gz" -C "$STAGE" "$name.d"
    echo "  packed $name.tar.gz"
}

for role in member anchor; do
    for arch in amd64 arm64; do
        stage_and_pack "$role" "$arch"
    done
done

# ★ SHA256SUMS.DEPLOY — the deploy family's OWN checksum file. The ★
# ★ release's SHA256SUMS covers the fixed 20-asset release shape ★
# ★ (T-8.5) and is NOT extended with deploy lines: appending would turn ★
# ★ the machine-checkable matrix into a moving target. Format is the ★
# ★ same, though: "<hex>  <name>", names sorted. ★
sum_line() {
    if command -v sha256sum > /dev/null 2>&1; then
        sha256sum "$1"
    else
        shasum -a 256 "$1"
    fi
}

# anchor sorts before member and amd64 before arm64, so this loop order
# writes the names sorted without relying on bash 4 (the builder runs
# with the system bash 3.2 on macOS too).
SUMS="$OUT/SHA256SUMS.deploy"
: > "$SUMS"
for role in anchor member; do
    for arch in amd64 arm64; do
        name="cmesh-deploy-$role-$VERSION-linux-$arch.tar.gz"
        if [ ! -f "$OUT/$name" ]; then
            echo "refusing to release: $name was not packed by the loop above" >&2
            exit 1
        fi
        (cd "$OUT" && sum_line "$name") >> "$SUMS"
    done
done

echo
echo "deploy bundles in $OUT:"
ls -la "$OUT"
echo
echo "SHA256SUMS.deploy:"
cat "$SUMS"
