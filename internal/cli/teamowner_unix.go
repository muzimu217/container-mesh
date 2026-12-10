//go:build unix

package cli

import (
	"os"
	"syscall"
)

// alignOwnerToRoster chowns path to the roster's uid/gid (and copies the
// roster's permission bits) when the two differ. Best effort by design: a
// non-root caller owns the file already, and a failed chown leaves the
// loader's actionable error as the operator's next step. (See the
// teams.json permission incident, ROUND-LOG §73⑬: root-written 0600 met a
// User=cmesh anchor and the loader refused it as tampering.)
func alignOwnerToRoster(path, rosterPath string) {
	roster, err := os.Stat(rosterPath)
	if err != nil {
		return
	}
	file, err := os.Stat(path)
	if err != nil {
		return
	}
	if file.Mode() != roster.Mode() {
		_ = os.Chmod(path, roster.Mode().Perm())
	}
	rosterStat, ok := roster.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	_ = os.Chown(path, int(rosterStat.Uid), int(rosterStat.Gid))
}
