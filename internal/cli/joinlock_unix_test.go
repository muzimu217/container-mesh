// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build !windows

package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestTheJoinLockHoldsOneProcessPerNetwork: a network's state directory
// joins from ONE process — a second join on the same directory must be
// refused with an operator-readable reason, and releasing the lock must
// make the directory joinable again. The D-7 concurrency guard rests on
// this lock; the Windows stub is covered by its own shape (nothing to
// flock there).
func TestTheJoinLockHoldsOneProcessPerNetwork(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "groups", "alpha")

	unlock, err := lockNetworkDir(dir)
	if err != nil {
		t.Fatalf("the first join takes the lock: %v", err)
	}

	_, err = lockNetworkDir(dir)
	if err == nil {
		t.Fatal("a second join on the same network directory must be refused while the lock is held")
	}
	if !strings.Contains(err.Error(), "another join process") {
		t.Fatalf("the double-join refusal must name the conflict so the operator can act:\n%v", err)
	}

	unlock()

	unlock2, err := lockNetworkDir(dir)
	if err != nil {
		t.Fatalf("after release the directory is joinable again: %v", err)
	}
	unlock2()
}
