#!/usr/bin/env bash
# install-deploy.sh — the one command of the cmesh deploy bundle.
#
# Upload the bundle to the machine, unpack it, put the credential where
# README-deploy.txt says, then run:
#
#   sudo ./install-deploy.sh --with-unit
#
# What it does:
#   1. copies the cmesh binary to $DESTDIR$PREFIX/bin/cmesh (0755)
#   2. copies README-deploy.txt to $DESTDIR$PREFIX/share/doc/cmesh/ (0644)
#   3. with --with-unit: installs the bundle's systemd unit to
#      $DESTDIR$CMESH_UNIT_DIR (default /etc/systemd/system), and — only
#      on a real install (no DESTDIR) with systemd actually running —
#      enables it, and starts it when the credential slot is filled.
#
# Safety properties (each one is load-bearing):
#   - This script NEVER deletes anything. It only creates directories and
#     copies files over the names it installs.
#   - Without --with-unit, systemd is not touched at all.
#   - A DESTDIR run is pure staging: no user is created, systemctl is not
#     called, the credential slot is not inspected. A prefixed run that
#     still talked to systemd would reach the REAL unit by NAME (see the
#     ★ comment in deploy/anchor/host.sh — that was measured restarting a
#     production anchor from a sandboxed regression), so staging skips it
#     by construction, not by a flag the caller must remember.
#   - systemd unavailable (container, an init-less box): a clear skip
#     notice and exit 0. The unit file is inert without systemd, and the
#     skip is not an error.
#   - The bundle NEVER carries a credential. The credential exists only
#     after the OPERATOR puts it into the slot this script names.
#
# Environment (all optional):
#   PREFIX             install prefix, absolute (default /usr/local)
#   DESTDIR            staging root for packaged installs, absolute
#                      (default: empty = a real install on this machine)
#   CMESH_UNIT_DIR     unit directory (default /etc/systemd/system)
#   CMESH_SKIP_SYSTEMD treat systemd as unavailable even if it is running
#                      (the offline regression's switch; the same name and
#                      meaning as CMESH_SKIP_SYSTEMD in deploy/anchor/host.sh)
#   CMESH_SYSTEMD_ROOT systemd detection directory (default
#                      /run/systemd/system; regression override)
set -euo pipefail

DEFAULT_BIN=/usr/local/bin/cmesh
PREFIX=${PREFIX:-/usr/local}
DESTDIR=${DESTDIR:-}
UNIT_DIR=${CMESH_UNIT_DIR:-/etc/systemd/system}
SYSTEMD_ROOT=${CMESH_SYSTEMD_ROOT:-/run/systemd/system}
SKIP_SYSTEMD=${CMESH_SKIP_SYSTEMD:-}

say() { printf 'install-deploy.sh: %s\n' "$*"; }
die() { printf 'install-deploy.sh: %s\n' "$*" >&2; exit 1; }
# usage_error is for the caller's own input (bad argument, bad variable):
# exit 2, like a flag-parse failure. die is for the bundle's state.
usage_error() { printf 'install-deploy.sh: %s\n' "$*" >&2; exit 2; }

usage() {
    cat <<'USAGE'
usage: [PREFIX=/usr/local] [DESTDIR=] install-deploy.sh [--with-unit]

  --with-unit   also install the systemd unit and enable it (starts it
                only when the credential slot is filled)
  -h, --help    this text

Environment:
  PREFIX              install prefix (default /usr/local)
  DESTDIR             staging root for packaged installs (no systemd,
                      no users, no credential checks)
  CMESH_UNIT_DIR      unit directory (default /etc/systemd/system)
  CMESH_SKIP_SYSTEMD  1 = treat systemd as unavailable
  CMESH_SYSTEMD_ROOT  detection directory (default /run/systemd/system)
USAGE
}

WITH_UNIT=0
for arg in "$@"; do
    case $arg in
        --with-unit) WITH_UNIT=1 ;;
        -h | --help)
            usage
            exit 0
            ;;
        *)
            printf "install-deploy.sh: unknown argument '%s'\n" "$arg" >&2
            usage >&2
            exit 2
            ;;
    esac
done

case $PREFIX in
    /*) ;;
    *) usage_error "PREFIX must be an absolute path (got '$PREFIX')" ;;
esac
case $DESTDIR in
    "" | /*) ;;
    *) usage_error "DESTDIR must be an absolute path (got '$DESTDIR')" ;;
esac
case $UNIT_DIR in
    /*) ;;
    *) usage_error "CMESH_UNIT_DIR must be an absolute path (got '$UNIT_DIR')" ;;
esac

HERE=$(cd "$(dirname "$0")" && pwd)

# --- the bundle must be intact -----------------------------------------
# Exactly one cmesh binary, exactly one unit (the unit's name is what
# tells member from anchor), exactly one README.
BIN_SRC=$HERE/cmesh
[ -f "$BIN_SRC" ] || die "the bundle is incomplete: $BIN_SRC is missing"
[ -s "$BIN_SRC" ] || die "the bundle is broken: $BIN_SRC is empty"
[ -x "$BIN_SRC" ] || die "the bundle is broken: $BIN_SRC is not executable"
README_SRC=$HERE/README-deploy.txt
[ -f "$README_SRC" ] || die "the bundle is incomplete: $README_SRC is missing"

UNIT_SRC=""
for f in "$HERE"/cmesh-*.service; do
    [ -e "$f" ] || continue
    if [ -n "$UNIT_SRC" ]; then
        die "the bundle is broken: more than one cmesh-*.service in $HERE"
    fi
    UNIT_SRC=$f
done
if [ -z "$UNIT_SRC" ]; then
    die "the bundle is incomplete: no cmesh-*.service unit in $HERE"
fi
UNIT_NAME=${UNIT_SRC##*/}

# The role decides which credential slot this machine needs filled.
case $UNIT_NAME in
    *member*)
        ROLE=member
        SLOT=/var/lib/cmesh-member/cred.txt
        ;;
    *discovery*)
        ROLE=anchor
        SLOT=/etc/cmesh/discovery.env
        SLOT2=/etc/cmesh/panel-token
        ;;
    *)
        die "cannot tell the role from the unit name '$UNIT_NAME' (expected *member*.service or *discovery*.service)"
        ;;
esac

# slot_ready reports whether the operator has put everything the role
# needs into its slots. It checks presence only — it never reads a
# credential, prints one, or logs anywhere a credential could land.
slot_ready() {
    case $ROLE in
        member) [ -s "$SLOT" ] ;;
        anchor) [ -s "$SLOT" ] && [ -s "$SLOT2" ] ;;
    esac
}

# print_slot_guidance is the missing-credential answer: WHERE the slot
# is, WHAT goes into it, and the exact commands to fill it and start.
print_slot_guidance() {
    case $ROLE in
        member)
            cat <<'GUIDE'

  The member's credential is missing: /var/lib/cmesh-member/cred.txt

  The unit runs: cmesh join --state /var/lib/cmesh-member --cred-file /var/lib/cmesh-member/cred.txt
  and cmesh join REFUSES to run without it: a missing or empty credential
  file is an error, never a fallback to another source.

  Fill the slot (as root):

    install -d -m 0700 -o cmesh -g cmesh /var/lib/cmesh-member
    printf '%s\n' 'cmesh1.<the string cmesh cred create printed>' > /var/lib/cmesh-member/cred.txt
    chown cmesh:cmesh /var/lib/cmesh-member/cred.txt
    chmod 600 /var/lib/cmesh-member/cred.txt
    systemctl start cmesh-member.service
    journalctl -u cmesh-member.service -f

  No credential yet? The account owner mints one on the anchor machine:

    cmesh cred create --disc <anchor-host:port> --state /var/lib/cmesh

GUIDE
            ;;
        anchor)
            cat <<'GUIDE'

  The anchor's configuration is incomplete. Both slots must exist:

    /etc/cmesh/discovery.env   KEY=value lines: CMESH_STATE, CMESH_ADDR,
                               CMESH_ANNOUNCE, CMESH_ACCOUNT_PUB (and
                               CMESH_PASSPHRASE where the operator's
                               secret process provides it). The keys are
                               documented in README-deploy.txt.
    /etc/cmesh/panel-token     the panel token (random hex, e.g.
                               `openssl rand -hex 24`); the panel's data
                               endpoint hands out the whole roster.

  Fill the slots (as root), then:

    chmod 600 /etc/cmesh/discovery.env /etc/cmesh/panel-token
    systemctl start cmesh-discovery.service
    journalctl -u cmesh-discovery.service -f

GUIDE
            ;;
    esac
}

# --- 1. the binary ------------------------------------------------------
install -d -m 0755 "$DESTDIR$PREFIX/bin"
install -m 0755 "$BIN_SRC" "$DESTDIR$PREFIX/bin/cmesh"
say "installed $DESTDIR$PREFIX/bin/cmesh"

# --- 2. the README ------------------------------------------------------
install -d -m 0755 "$DESTDIR$PREFIX/share/doc/cmesh"
install -m 0644 "$README_SRC" "$DESTDIR$PREFIX/share/doc/cmesh/README-deploy.txt"
say "installed $DESTDIR$PREFIX/share/doc/cmesh/README-deploy.txt"

# --- 3. the unit (with --with-unit only) --------------------------------
UNIT_DST=""
if [ "$WITH_UNIT" -eq 1 ]; then
    install -d -m 0755 "$DESTDIR$UNIT_DIR"
    UNIT_DST=$DESTDIR$UNIT_DIR/$UNIT_NAME
    install -m 0644 "$UNIT_SRC" "$UNIT_DST"
    # The unit template bakes the default prefix into ExecStart. A
    # different PREFIX means a different binary path, so the INSTALLED
    # copy is rewritten to match — the bundle's own file stays untouched.
    # sed writes to a new file and moves it over: GNU and BSD sed
    # disagree about what -i means.
    if [ "$PREFIX/bin/cmesh" != "$DEFAULT_BIN" ]; then
        sed "s|$DEFAULT_BIN|$PREFIX/bin/cmesh|g" "$UNIT_DST" > "$UNIT_DST.rewrite"
        mv -f "$UNIT_DST.rewrite" "$UNIT_DST"
        say "rewrote the unit's binary path to $PREFIX/bin/cmesh"
    fi
    say "installed $UNIT_DST"
else
    say "no --with-unit: systemd not touched; the unit file stays in the bundle ($UNIT_NAME)"
fi

# --- 4. activation (real install + --with-unit only) --------------------
if [ "$WITH_UNIT" -eq 0 ]; then
    exit 0
fi
if [ -n "$DESTDIR" ]; then
    say "DESTDIR staging run: nothing was enabled, no user was created, no slot was checked."
    say "on the target machine: systemctl daemon-reload && systemctl enable --now $UNIT_NAME"
    exit 0
fi

systemd_available() {
    [ "$SKIP_SYSTEMD" = "1" ] && return 1
    [ -d "$SYSTEMD_ROOT" ] || return 1
    command -v systemctl > /dev/null 2>&1
}

if ! systemd_available; then
    if [ "$SKIP_SYSTEMD" = "1" ]; then
        say "CMESH_SKIP_SYSTEMD=1: skipping daemon-reload/enable by request."
    else
        say "systemd was not detected on this host (no $SYSTEMD_ROOT, or no systemctl in PATH)."
    fi
    say "skipping daemon-reload/enable — this is a skip, not an error. The unit file is installed and inert:"
    say "  $UNIT_DST"
    say "when systemd is available: systemctl daemon-reload && systemctl enable --now $UNIT_NAME"
    if slot_ready; then
        say "the credential slot is filled; the service will start once systemd runs the unit."
    else
        print_slot_guidance
    fi
    exit 0
fi

# systemd IS running: the unit needs its user, and the state directory
# needs to exist before the operator drops the credential into it.
STATE_DIR=""
case $ROLE in
    member) STATE_DIR=/var/lib/cmesh-member ;;
    anchor) STATE_DIR=/var/lib/cmesh ;;
esac

if [ "$(id -u)" -eq 0 ]; then
    if ! getent group cmesh > /dev/null 2>&1; then
        groupadd --system cmesh
        say "created system group cmesh"
    fi
    if ! id -u cmesh > /dev/null 2>&1; then
        useradd --system --gid cmesh --home-dir "$STATE_DIR" --shell /usr/sbin/nologin cmesh
        say "created system user cmesh"
    fi
    install -d -m 0700 -o cmesh -g cmesh "$STATE_DIR"
    say "state directory ready: $STATE_DIR (0700 cmesh:cmesh)"
elif ! id -u cmesh > /dev/null 2>&1; then
    say "note: no user 'cmesh' on this host and this install is not running as root."
    say "the unit runs as User=cmesh — create the user (useradd --system cmesh) before starting the service."
fi

systemctl daemon-reload
if slot_ready; then
    systemctl enable --now "$UNIT_NAME"
    say "enabled and started $UNIT_NAME"
    say "logs: journalctl -u $UNIT_NAME -f"
else
    # Enabled but NOT started: starting a member without its credential
    # would burn the start-limit and stop in a failed state, which is a
    # worse first-run experience than a clear instruction.
    systemctl enable "$UNIT_NAME"
    say "enabled $UNIT_NAME (not started)"
    print_slot_guidance
fi
