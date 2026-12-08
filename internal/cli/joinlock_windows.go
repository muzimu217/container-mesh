// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build windows

package cli

// The per-network join lock (windows implementation).
//
// Windows has no flock; LockFileEx on the lock file plays the same role,
// but the byte-range lock carries different semantics for inheritance and
// is not what this codebase's unix deployments use. Until multi-homing is
// exercised on windows (it has never been a target of the real-machine
// rounds), the lock is a no-op and the invariant rests on the operator
// running one join per network directory — the same invariant the product
// had before the lock existed on unix.
func lockNetworkDir(dir string) (func(), error) {
	return func() {}, nil
}
