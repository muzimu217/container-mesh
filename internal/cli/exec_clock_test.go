// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"testing"
	"time"
)

// TestConnectClockPutsItsTwoEventsInOrder: "the budget ran out" and "the
// session is open" cannot both count. Whichever comes first is the one that
// happened; the other does nothing.
//
// ★ THE MUTATION THAT MAKES THIS RED. ★
//
// In connectClock.expire (exec_clock.go), drop the `if c.stopped` return (or
// the mutex): a clock that fires after the session opened cancels a command
// that is already running.
func TestConnectClockPutsItsTwoEventsInOrder(t *testing.T) {
	t.Parallel()
	t.Run("the session opened first", func(t *testing.T) {
		cancelled := false
		c := newConnectClock(time.Hour, func() { cancelled = true })
		c.stop()
		// The clock firing late must do nothing.
		c.expire(func() { cancelled = true })
		if c.ranOut() || cancelled {
			t.Fatal("a clock that was stopped still counted as run out")
		}
	})
	t.Run("the budget ran out first", func(t *testing.T) {
		cancelled := false
		c := newConnectClock(time.Hour, func() { cancelled = true })
		c.expire(func() { cancelled = true })
		// The session opening afterwards does not undo it.
		c.stop()
		if !c.ranOut() || !cancelled {
			t.Fatal("a clock that fired was not reported as run out")
		}
	})
	t.Run("no budget is no clock", func(t *testing.T) {
		if c := newConnectClock(0, func() {}); c.ranOut() {
			t.Fatal("a zero budget was reported as run out")
		}
	})
}
