#!/usr/bin/env bash
# The installer's remote block must be SELF-CONTAINED.
#
# ★ WHY (Round 129). The remote block is a heredoc:
#
#     ssh … bash -s <<REMOTE
#     …
#     REMOTE
#
# The body runs in the REMOTE shell. A function defined in THIS script
# does not exist there. So the first `say` inside the block failed with
# "say: command not found", and because the remote block runs under
# `set -e` the whole install stopped there: the user was created and
# NOTHING ELSE — no binary, no env file, no unit, no start.
#
# ★ That is the worst shape for a script whose stated purpose is
# "a reinstall should be a command, not an investigation": it failed on
# the first step after the user, and the error named a shell function
# rather than the thing that was missing.
#
# This check finds the class: any command the remote block uses that is
# only defined in the outer script.

set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="$HERE/install.sh"

if [ ! -f "$SCRIPT" ]; then
  echo "FAIL: the installer is not at $SCRIPT"
  exit 1
fi

# The remote block: between the heredoc opener and its terminator.
#
# ★ The opener may be QUOTED (`<<'REMOTE'`) or not (`<<REMOTE`).
# The quoted form is the STRONGER one: it stops the LOCAL shell from
# expanding anything in the body before the body reaches the remote
# machine. (An unquoted heredoc silently replaced a remote-only path
# with the local shell's empty string — the block then ran
# `install -d … ""` and complained about a missing argument.)
#
# So the matcher accepts both, and the check below requires the QUOTED
# form.
block=$(awk '
  /<<.?.?REMOTE/ { inside = 1; next }
  inside && /^REMOTE$/ { inside = 0; next }
  inside { print }
' "$SCRIPT")

if [ -z "$block" ]; then
  echo "FAIL: the installer has no remote block — did the shape change?"
  exit 1
fi

# ★ THE HEREDOC MUST BE QUOTED. Otherwise the local shell expands
# every $var in the body before the body ever reaches the remote
# machine — and a variable that only the remote shell has becomes the
# local shell's EMPTY string, silently.
#
# ★ THE CHECK MUST LOOK AT THE OPENER, NOT AT ANY MENTION. (Round 129.)
# The first version of this check was `grep -qE "<<'REMOTE'"` over the
# whole file — and the MUTANT SURVIVED, because the file's own
# COMMENT quotes the form it is talking about. A grep that finds the
# word in a comment is not a guard.
#
# So the opener is matched where it is: on the line that also carries
# the ssh, and the whole word must be quoted there.
opener=$(grep -nE "bash -s <<" "$SCRIPT" | head -1)
if [ -z "$opener" ]; then
  echo "FAIL: the installer has no remote heredoc opener — did the shape change?"
  exit 1
fi
case "$opener" in
  *"<<'REMOTE'"*) : ;;                    # quoted: correct
  *"<<REMOTE"*)
    echo "FAIL: the remote heredoc is not quoted (<<REMOTE)."
    echo "      An unquoted heredoc lets the LOCAL shell expand the body before"
    echo "      the remote machine sees it: a remote-only path becomes empty,"
    echo "      and a local path leaks into the remote command."
    exit 1
    ;;
  *)
    echo "FAIL: the remote heredoc opener is not REMOTE: $opener"
    exit 1
    ;;
esac

# The functions the outer script defines.
outer_functions=$(sed -n 's/^\([a-zA-Z_][a-zA-Z0-9_]*\)() *{.*/\1/p' "$SCRIPT")

fail=0

for fn in $outer_functions; do
  # Does the remote block call it?
  if printf '%s\n' "$block" | grep -qE "(^|[^a-zA-Z0-9_])${fn}([^a-zA-Z0-9_]|$)"; then
    # Is it ALSO defined inside the remote block?
    if ! printf '%s\n' "$block" | grep -qE "^\s*${fn}\(\) *\{"; then
      echo "FAIL: the remote block calls \`${fn}\`, which is defined in the outer script only."
      echo "      The heredoc body runs in the REMOTE shell, where that function does not exist:"
      echo "      the first call fails, and with \`set -e\` the install stops there."
      fail=1
    fi
  fi
done

if [ "$fail" != 0 ]; then
  exit 1
fi

echo "ok: the remote block is self-contained"
exit 0
