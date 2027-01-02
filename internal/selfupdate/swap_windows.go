// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build windows

package selfupdate

import (
	"fmt"
	"os"
	"path/filepath"
)

// swapBinary installs tmp over exe, keeping the current bytes as prev.
//
// Windows does not let a running executable be overwritten or deleted,
// but it does let it be RENAMED: the old file moves aside under its new
// name and the new one takes the path. That is two renames, so there is
// a short window in which exe is missing; a failure in it puts the old
// file back before returning.
func swapBinary(exe, tmp, prev string) error {
	_ = os.Remove(prev)
	if err := os.Rename(exe, prev); err != nil {
		return fmt.Errorf("keeping a rollback copy: %w", err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		// Put the running file back where it was.
		if berr := os.Rename(prev, exe); berr != nil {
			return fmt.Errorf("moving the new binary into place: %v (and restoring the old one: %v)", err, berr)
		}
		return fmt.Errorf("moving the new binary into place: %w", err)
	}
	syncDir(filepath.Dir(exe))
	return nil
}

// restorePrev puts the rollback copy back over exe. The file currently
// at exe — the build that is being rolled back — is kept under a
// .failed name rather than deleted: a running executable cannot be.
func restorePrev(exe, prev string) error {
	if _, err := os.Stat(prev); err != nil {
		return fmt.Errorf("the rollback copy %s is missing: %w", prev, err)
	}
	_ = os.Remove(exe + ".failed")
	if err := os.Rename(exe, exe+".failed"); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(prev, exe); err != nil {
		return err
	}
	return nil
}

func copyFile(src, dst string, perm os.FileMode) error {
	blob, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, blob, perm)
}

func syncDir(string) {}
