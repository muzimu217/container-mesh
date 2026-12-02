// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build unix

package identity

import (
	"os"
	"syscall"
)

// ownerOf reports the uid and gid that own a file, when the platform
// exposes them.
//
// ★ WHY THIS IS A PLATFORM FILE AND NOT AN INLINE TYPE ASSERTION.
//
// The ownership inheritance in SaveMembers keeps the roster readable by
// the anchor's service user whoever wrote it last. On a platform whose
// syscall package has no Stat_t — Windows — the inheritance simply does
// not apply, and ownerOf must say so by returning false.
//
// ★ ★ THIS USED TO BE AN INLINE `fi.Sys().(*syscall.Stat_t)` IN THE
// ★ ★ SHARED FILE, and the Windows build broke for three weeks
// ★ ★ (8901d5c, 2026-11-19) without anything noticing — because CI
// ★ ★ cross-compiles only linux/amd64 and linux/arm64. The failure was
// ★ ★ found by the rc3 release build, which compiles all six targets.
func ownerOf(fi os.FileInfo) (int, int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}
