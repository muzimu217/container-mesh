// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build !windows

package cli

// The per-network join lock (unix implementation).
//
// One machine, one identity, one announcer: a network's state directory is
// joined by AT MOST ONE join process. A second one would announce the same
// DeviceID from another process — the exact shape the "one machine one
// announcer" decision (issue #8 D-7) exists to prevent — and a bare rejoin
// racing an operator's explicit join would fight over the same discovery
// session.
//
// The lock is an flock on <dir>/join.lock: it dies with the process (a
// crashed join leaves no stale lock behind), and it is held for the whole
// join lifetime, so two joins on the same network state directory cannot
// overlap.

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// lockNetworkDir takes the join lock for a network's state directory. The
// returned unlock releases it and must be called exactly once (the usual
// defer shape). The lock file itself is 0600: it sits next to the device's
// encrypted identity and nobody but the owning account needs it.
func lockNetworkDir(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create the state directory %s: %w", dir, err)
	}
	path := filepath.Join(dir, "join.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the join lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf(
			"another join process is already running for %s (a network's state directory joins from one process only)", dir)
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
