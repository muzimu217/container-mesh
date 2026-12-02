// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build windows

package identity

import "os"

// ownerOf reports that Windows exposes no uid/gid: the ownership
// inheritance in SaveMembers is skipped, and the roster keeps the mode
// its writer gave it.
//
// ★ See owner_unix.go for why this is a platform file: the inline
// ★ type assertion on syscall.Stat_t broke the Windows build for three
// ★ weeks, and only a full six-target release build found it.
func ownerOf(fi os.FileInfo) (int, int, bool) {
	return 0, 0, false
}
