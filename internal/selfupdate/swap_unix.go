// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build !windows

package selfupdate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// swapBinary installs tmp over exe, keeping the current bytes as prev.
//
// On POSIX a running binary cannot be opened for writing, but it can be
// replaced by a rename: the running process keeps its (now unlinked)
// inode. So the old bytes are COPIED to prev first — the running file is
// never renamed away, and there is no moment at which exe is missing —
// and the new file is renamed onto the path. Each step is a single
// filesystem operation; a crash before the last rename leaves the old
// binary running with a stray prev beside it, which the marker check at
// the next start clears.
func swapBinary(exe, tmp, prev string) error {
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}
	if err := copyFile(exe, prev+".tmp", info.Mode().Perm()); err != nil {
		return fmt.Errorf("keeping a rollback copy: %w", err)
	}
	if err := os.Rename(prev+".tmp", prev); err != nil {
		return fmt.Errorf("keeping a rollback copy: %w", err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		return fmt.Errorf("moving the new binary into place: %w", err)
	}
	syncDir(filepath.Dir(exe))
	return nil
}

// restorePrev puts the rollback copy back over exe.
func restorePrev(exe, prev string) error {
	if _, err := os.Stat(prev); err != nil {
		return fmt.Errorf("the rollback copy %s is missing: %w", prev, err)
	}
	if err := os.Rename(prev, exe); err != nil {
		return err
	}
	syncDir(filepath.Dir(exe))
	return nil
}

// copyFile copies src to dst with the given permissions and flushes it,
// so a rollback copy that exists is also one that is on disk.
func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, perm)
}

// syncDir flushes a directory entry, so a rename is on disk before the
// process that made it goes away.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
