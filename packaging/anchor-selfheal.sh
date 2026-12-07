#!/bin/sh
# Anchor self-heal for a host whose public IP can change under it.
#
# Aliyun reassigns the public IP of a pay-as-you-go instance on stop/start
# (measured 2026-12-07 on the designated test host: 8.155.143.49 ->
# 47.113.200.83). Two things carry that address, and both break silently when
# it moves:
#
#   1. the --announce flag, which the anchor publishes into the roster. Every
#      member would then dial the dead address;
#   2. the discovery address baked into every issued credential at issue time
#      (join has no --disc flag), so every existing credential names a dead
#      host and no new member can join.
#
# This script keeps both in agreement with the CURRENT public IP. It is
# idempotent: when the IP has not changed it prints nothing and exits 0.
#
# Install (as root, on the anchor host):
#   install -m 0755 cmesh-anchor-selfheal.sh /usr/local/bin/
#   # and a timer, see packaging/systemd/cmesh-anchor-selfheal.{service,timer}
#
# Environment (all optional, the defaults are the shipped layout):
#   CMESH_ENV_FILE   default /etc/cmesh/discovery.env
#   CMESH_STATE      default /var/lib/cmesh
#   CMESH_UNIT       default cmesh-discovery
#   CMESH_ANCHOR_BIN default /opt/container-mesh/current/cmesh
#   CMESH_CRED_OUT   default $CMESH_STATE/last-cred.txt
set -eu

ENV_FILE=${CMESH_ENV_FILE:-/etc/cmesh/discovery.env}
STATE=${CMESH_STATE:-/var/lib/cmesh}
UNIT=${CMESH_UNIT:-cmesh-discovery}
ANCHOR_BIN=${CMESH_ANCHOR_BIN:-/opt/container-mesh/current/cmesh}
CRED_OUT=${CMESH_CRED_OUT:-$STATE/last-cred.txt}

log() { echo "cmesh-selfheal: $*"; }

# The metadata service is the authoritative answer on a cloud host: it cannot
# be confused by a proxy or a NAT the way an external echo service can. The
# echo fallback exists for hosts without a metadata service.
public_ip() {
    curl -sf --max-time 5 \
        http://100.100.100.200/latest/meta-data/eipv4 2>/dev/null && return 0
    curl -sf --max-time 8 https://ifconfig.me/ip 2>/dev/null && return 0
    return 1
}

ip=$(public_ip) || { log "cannot determine the public IP; leaving the anchor alone"; exit 0; }
case "$ip" in
    ''|*[!0-9.]*|*.*.*.*.*) log "the public IP read back as '$ip', which is not an IPv4 address; refusing to touch the anchor"; exit 1 ;;
esac

current=$(sed -n 's/^CMESH_ANNOUNCE=//p' "$ENV_FILE" 2>/dev/null | tail -1)
want=$ip:4500
if [ "$current" = "$want" ]; then
    exit 0
fi

# ★ THE ENV IS WHERE THE UNIT READS IT FROM. Changing the drop-in's copy of
# the address by hand is what made the 2026-12-07 outage take three attempts:
# the drop-in had the whole ExecStart line written out with the old IP in it,
# so editing the unit's ${CMESH_ANNOUNCE} had no effect at all. The drop-in
# shipped with this script keeps the line generic for that reason.
if grep -q '^CMESH_ANNOUNCE=' "$ENV_FILE" 2>/dev/null; then
    # ★ PORTABLE IN-PLACE REWRITE. `sed -i` takes no argument on GNU sed and
    # requires one on BSD sed, so it cannot be spelled portably; writing to a
    # sibling temp file and renaming is the form that works on both.
    tmp="$ENV_FILE.selfheal.tmp"
    sed "s|^CMESH_ANNOUNCE=.*|CMESH_ANNOUNCE=$want|" "$ENV_FILE" > "$tmp"
    chmod --reference="$ENV_FILE" "$tmp" 2>/dev/null || chmod 0640 "$tmp"
    mv "$tmp" "$ENV_FILE"
else
    printf 'CMESH_ANNOUNCE=%s\n' "$want" >> "$ENV_FILE"
fi
systemctl restart "$UNIT"
log "announce $current -> $want; $UNIT restarted"

# The credentials name the old address at issue time, so issue a fresh one and
# leave it where the operator picks it up (never print it to the journal).
pass=$(sed -n 's/^CMESH_PASSPHRASE=//p' "$ENV_FILE" 2>/dev/null | tail -1)
if [ -n "$pass" ]; then
    ( umask 077
      "$ANCHOR_BIN" cred create --disc "$ip:18090" --ttl 720h --max-devices 8 \
          --state "$STATE" -account-passphrase "$pass" > "$CRED_OUT" 2>/dev/null ) \
        || log "credential issuance failed; the anchor itself is healthy"
    # ★ NOT `[ -s ] && log` AS THE LAST COMMAND: when the file is empty the
    # whole && list returns 1, and as the script's final statement that
    # becomes the script's exit status — a healthy run that reports failure.
    if [ -s "$CRED_OUT" ]; then
        log "fresh credential written to $CRED_OUT"
    fi
fi
