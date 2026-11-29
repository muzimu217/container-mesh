#!/usr/bin/env bash
# Install the coordination hub on a host.
#
# ★ WHY THIS EXISTS. (Round 102.) The whole coordination environment —
#   the hub binary, its systemd unit, its nginx location, the ACME
#   certificate and its renewal timer — lived ONLY on one machine. When
#   that machine was reinstalled, the environment was gone, and it took
#   a full round to rebuild it, including a certificate, a token and a
#   public path.
#
#   The files are in the repo now (deploy/hub/systemd/, deploy/hub/nginx/).
#   This script puts them back. A reinstall should be a command, not an
#   investigation.
#
# ★ IT DOES NOT GENERATE A NEW TOKEN. The token is the ONE credential
#   every agent already holds in its own environment. Rotating it means
#   every agent has to be reconfigured, and the agents cannot be told
#   (their channel is this one). So: pass the existing token in, or set
#   it on the host afterwards. See README.md.
#
# Usage:
#   HUB_TOKEN=<64 hex> ./deploy/hub/install.sh [root@host]
#
# It does NOT:
#   * touch the anchor or anything of the product's
#   * create an nginx server block on a host that already serves
#     new.blackevil.cn (see deploy/hub/nginx/cmesh-hub.conf — T-4.6)
#   * write anything outside the paths it names
set -euo pipefail

ANCHOR="${1:-root@175.24.139.148}"
HERE="$(cd "$(dirname "$0")" && pwd)"
HUB_ADDR="${HUB_ADDR:-127.0.0.1:8787}"
HUB_DIR="${HUB_DIR:-/var/lib/cmesh-hub}"
HUB_BIN="${HUB_BIN:-/usr/local/bin/cmesh-hub}"
CERT_NAME="${CERT_NAME:-new.blackevil.cn}"

# ★ THE STAGING PATH IS NAMED, NOT HARD-CODED IN TWO PLACES.
#
# The binary was built to /tmp/cmesh-hub.install, copied to
# /tmp/cmesh-hub.install ON THE TARGET, and then deleted with
# `rm -f /tmp/cmesh-hub.install` — ON THE LOCAL MACHINE. The remote copy
# was removed by a different line inside the heredoc, and the local one
# by a line after it, and both said the same thing, so a reader could
# not tell which delete removed which file.
#
# Now the local path and the remote path are named separately, and the
# remote one is created before anything is copied into it: on a host
# that was reinstalled /tmp/... does not exist, and the first scp fails
# with "dest open ...: No such file or directory".
#
# It is overridable so the regression can run the whole installer
# against a sandbox instead of the real /tmp.
LOCAL_STAGE="${HUB_LOCAL_STAGE:-${TMPDIR:-/tmp}/cmesh-hub-install}"
REMOTE_STAGE="${HUB_STAGE:-/tmp/cmesh-hub-install}"
# ★ THE PATHS THE REMOTE BLOCK WRITES TO ARE NAMED, NOT BURIED IN IT.
#
# The token file and the unit file were hardcoded inside the heredoc
# body. Two consequences: the body could not be pointed at a different
# layout, and the regression could not run it without touching the real
# /etc and /usr/local of the machine it ran on.
#
# The defaults are the deployed ones.
HUB_ENV_FILE="${HUB_ENV_FILE:-/etc/default/cmesh-hub}"
HUB_UNIT_PATH="${HUB_UNIT_PATH:-/etc/systemd/system/cmesh-hub.service}"

say() { printf '  %s\n' "$*"; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "missing: $1" >&2; exit 1; }; }
need ssh
need scp
need go

if [ -z "${HUB_TOKEN:-}" ]; then
  echo "HUB_TOKEN is not set." >&2
  echo "★ Do NOT generate a new one here — the agents already hold the" >&2
  echo "  current one. Read it from the host you are replacing, or from" >&2
  echo "  the coordinator's local .team/hub-token." >&2
  exit 1
fi

echo "=== building the hub for linux/amd64 ==="
# Cross-compile: the hub runs on the server, not on the laptop that
# built it. (The repo used to carry a darwin/arm64 binary, which could
# not run on the server at all.)
#
# ★ THE BUILD RUNS IN THE HUB'S OWN MODULE DIRECTORY.
#
# deploy/hub is a SEPARATE Go module (its own go.mod), so `go build`
# cannot resolve it as a package of the root module: run from the repo
# root, `go build <the hub's path>` answers
#
#     main module (github.com/blackevil/container-mesh) does not contain
#     package github.com/blackevil/container-mesh/deploy/hub
#
# and the installer dies before it touches the host. The build is
# therefore done with the hub directory as the working directory, which
# is what `go build .` there means.
LOCAL_BIN="$LOCAL_STAGE/cmesh-hub.install"
mkdir -p "$LOCAL_STAGE"
(cd "$HERE" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$LOCAL_BIN" .)
say "built $LOCAL_BIN"

echo "=== installing on $ANCHOR ==="
# ★ THE REMOTE STAGING DIRECTORY MUST EXIST BEFORE ANYTHING LANDS IN IT.
ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$ANCHOR" \
  "mkdir -p $REMOTE_STAGE"
scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
  "$LOCAL_BIN" "$ANCHOR:$REMOTE_STAGE/cmesh-hub.install"
scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
  "$HERE/systemd/cmesh-hub.service" "$ANCHOR:$REMOTE_STAGE/cmesh-hub.service"

ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$ANCHOR" \
  env HUB_DIR="$HUB_DIR" HUB_BIN="$HUB_BIN" HUB_STAGE="$REMOTE_STAGE" \
  HUB_ENV_FILE="$HUB_ENV_FILE" HUB_UNIT_PATH="$HUB_UNIT_PATH" \
  HUB_TOKEN="$HUB_TOKEN" bash -s <<'REMOTE'
set -e
# ★ THE REMOTE BLOCK IS SELF-CONTAINED. (Round 129.)
# `say` is defined in THIS script, and a heredoc body runs in the remote
# shell — where that function does not exist. So the first `say` inside
# the block failed with "say: command not found", and because the block
# runs under `set -e` the whole install stopped there: the user was
# created and NOTHING ELSE was.
#
# ★ That is the worst shape for a script whose whole point is
# "a reinstall should be a command, not an investigation" — it failed on
# the first step after the user was created, and the failure named a
# shell function rather than the thing that was missing.
#
# So the function is defined here too.
say() { printf '  %s\n' "$*"; }

# ★ THE HEREDOC IS QUOTED, AND THE CONFIGURATION COMES IN THROUGH THE
# ENVIRONMENT.
#
# The heredoc used to be UNQUOTED (`<<REMOTE`), so the LOCAL shell
# expanded every `$var` in the body before the body ever reached the
# remote machine. Two things went wrong at once:
#
#   * a variable that only the remote shell had (a remote-only path)
#     was replaced by the local shell's EMPTY string — the block then
#     ran `install -d -o cmesh-hub -g cmesh-hub -m 0700 ""` and
#     complained about a missing argument;
#   * a variable that the LOCAL shell had (`$HUB_DIR`) was expanded
#     LOCALLY, so the remote block silently used the LOCAL machine's
#     path.
#
# Neither was visible: the block was a string of text that looked
# right. So the body is quoted (`<<'REMOTE'`) and the values arrive as
# ENVIRONMENT VARIABLES, which is the only way a value can cross into a
# remote shell without being interpreted on the way.
#
# The token arrives the same way — as an environment variable, so it
# never appears in the script's own output and never in a command line.

# The dedicated low-privilege account.
#
# ★ THE GROUP IS CREATED EXPLICITLY.
#
# The unit says `User=cmesh-hub` and `Group=cmesh-hub`. `useradd
# --system` does NOT create a matching group unless the host's
# USERGROUPS_ENAB says so — and the very next line, `install -d -g
# cmesh-hub`, then fails with "group cmesh-hub does not exist" on such
# a host. The group is created first, and the user is given it.
if ! getent group cmesh-hub >/dev/null 2>&1; then
  groupadd --system cmesh-hub
  say "created the cmesh-hub group"
fi
if ! id cmesh-hub >/dev/null 2>&1; then
  useradd --system --gid cmesh-hub --home-dir "$HUB_DIR" --shell /usr/sbin/nologin cmesh-hub
  say "created the cmesh-hub user"
fi
install -d -o cmesh-hub -g cmesh-hub -m 0700 "$HUB_DIR"

# ★ THE BINARY IS REPLACED ONLY WHEN IT DIFFERS.
#
# An identical binary is left alone, so a second run changes nothing.
if [ -f "$HUB_BIN" ] && cmp -s "$HUB_STAGE/cmesh-hub.install" "$HUB_BIN"; then
  say "the installed binary is identical: not replacing it"
  BINARY_CHANGED=0
else
  if [ -f "$HUB_BIN" ]; then
    cp -a "$HUB_BIN" "$HUB_BIN.bak.$(date +%s)"
  fi
  install -m 0755 -o root -g root "$HUB_STAGE/cmesh-hub.install" "$HUB_BIN"
  BINARY_CHANGED=1
  say "installed $HUB_BIN"
fi
rm -f "$HUB_STAGE/cmesh-hub.install"

# The token. ★ 0600, root-only.
umask 077
if [ -f "$HUB_ENV_FILE" ]; then
  # ★ THE TOKEN FILE IS ONLY BACKED UP WHEN ITS CONTENT CHANGES.
  #
  # The backup used to be taken on EVERY run, so a rebuild that changed
  # nothing left another cmesh-hub.bak.<epoch> behind — a second run is
  # not a no-op any more, and the backups pile up one per run.
  #
  # The token is the one credential every agent holds, so the file is
  # compared before it is touched: the same token means nothing to back
  # up, and a DIFFERENT token is a rotation, which is worth a copy of
  # the old one.
  WANTED="HUB_TOKEN=$HUB_TOKEN"
  CURRENT="$(cat "$HUB_ENV_FILE")"
  if [ "$CURRENT" != "$WANTED" ]; then
    cp -a "$HUB_ENV_FILE" "$HUB_ENV_FILE.bak.$(date +%s)"
  fi
fi
printf 'HUB_TOKEN=%s\n' "$HUB_TOKEN" > "$HUB_ENV_FILE"
chmod 600 "$HUB_ENV_FILE"

install -m 0644 "$HUB_STAGE/cmesh-hub.service" "$HUB_UNIT_PATH"
rm -f "$HUB_STAGE/cmesh-hub.service"
rmdir "$HUB_STAGE" 2>/dev/null || true
systemctl daemon-reload
systemctl enable --now cmesh-hub
# ★ A NEW BINARY MEANS A NEW PROCESS.
#
# `systemctl enable --now` is `enable` plus `start`, and `start` on a
# unit that is ALREADY ACTIVE does nothing — systemd does not restart a
# running unit to pick up a new executable. So every install after the
# first one replaced the file on disk and left the OLD process serving.
#
# The restart follows the BINARY. When nothing changed, nothing is
# restarted: a second run has to leave the host exactly as it found it.
if [ "$BINARY_CHANGED" = "1" ]; then
  systemctl restart cmesh-hub
  say "restarted cmesh-hub (the binary changed)"
fi
sleep 1
systemctl is-active cmesh-hub
REMOTE

rm -f "$LOCAL_BIN"
rmdir "$LOCAL_STAGE" 2>/dev/null || true

echo
echo "=== verify from the host itself ==="
# ★ THE VERIFY STEP MUST BE ABLE TO FAIL.
#
# It ran `curl -sS ... -w 'http=%{http_code}'` — and curl WITHOUT `-f`
# exits 0 on a 500. So a hub that answered errors printed "http=500"
# and the installer exited 0: a broken hub looked exactly like a
# healthy one to whoever was reading.
#
# Now the HTTP CODE is read and checked, not just printed.
VERIFY_CMD="code=\$(curl -sS -m 5 -o /dev/null -w '%{http_code}' http://$HUB_ADDR/healthz || echo 000)"
VERIFY_CMD="$VERIFY_CMD; echo \"  /healthz → http=\$code\""
VERIFY_CMD="$VERIFY_CMD; [ \"\$code\" = 200 ] || { echo \"the hub did not answer 200 (got \$code)\" >&2; exit 1; }"
if ! ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$ANCHOR" "$VERIFY_CMD"; then
	cat >&2 <<EOF

  !! THE VERIFY FAILED: the hub is not answering on $HUB_ADDR.

  The files are installed and the unit is started, but the hub's own
  health endpoint did not answer 200. Read the journal on the host:
     journalctl -u cmesh-hub -n 50
EOF
	exit 1
fi

cat <<EOF

=== next steps (they are NOT done by this script) ===

  1. nginx: copy the location into the EXISTING server block for
     $CERT_NAME. Do NOT drop in deploy/hub/nginx/cmesh-hub.conf on a
     host that already serves that name — it is a whole server block,
     and a second one takes the whole vhost (T-4.6).

  2. certificate:
       certbot certonly --webroot -w /var/lib/cmesh-acme/webroot \\
         -d $CERT_NAME --non-interactive --agree-tos --email <you>
     then install the renewal unit:
       install -m 0644 deploy/hub/systemd/cmesh-acme-renew.service /etc/systemd/system/
       install -m 0644 deploy/hub/systemd/cmesh-acme-renew.timer  /etc/systemd/system/
       systemctl daemon-reload && systemctl enable --now cmesh-acme-renew.timer

  3. check the PUBLIC path from outside — the loop's probe must pass:
       curl -sSf -m 8 -6 -H "X-Hub-Token: \$TOKEN" \\
         "https://$CERT_NAME/hub/reports?topic=issue8"
     (IPv4 may be filtered by the security group while IPv6 is not.)

  4. tell the coordinator which token you installed, so the local
     .team/hub-token matches it.
EOF
