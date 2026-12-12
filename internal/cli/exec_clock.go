// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"context"
	"sync"
	"time"
)

// connectClock is `cmesh exec --timeout`: it runs until the session is open,
// then stops. It is a clock and not a deadline on the context because a
// deadline cannot be taken back, and a command may legitimately run for
// hours once it has started.
//
// The two events — "the budget ran out" and "the session is open" — are put
// in order by a mutex, so they cannot both count. Without it a clock that
// fires in the same instant the session opens would cut a command that is
// already running, and tell the operator that connecting took too long.
type connectClock struct {
	mu       sync.Mutex
	stopped  bool
	timedOut chan struct{}
}

// newConnectClock starts a clock of the given budget. A budget of zero is no
// clock: the transport's own timeouts are the only bound.
func newConnectClock(budget time.Duration, cancel context.CancelFunc) *connectClock {
	c := &connectClock{timedOut: make(chan struct{})}
	if budget > 0 {
		time.AfterFunc(budget, func() { c.expire(cancel) })
	}
	return c
}

// expire is what the clock does when it fires. It does nothing if the
// session opened first.
func (c *connectClock) expire(cancel context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	close(c.timedOut)
	cancel()
}

// stop is called once the session is open. From here the clock is off.
func (c *connectClock) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
}

// ranOut reports whether the budget ran out before the session opened.
func (c *connectClock) ranOut() bool {
	select {
	case <-c.timedOut:
		return true
	default:
		return false
	}
}
