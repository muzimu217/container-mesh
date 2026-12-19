// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// The member's trunk retry: a failed dial and a connection that worked and
// then ended are different events, and they get different waits.
//
// They did not used to be. mesh.JoinRelayTrunk never returns nil, and the
// loop looked for nil before it reset its backoff, so every anchor restart
// was counted as one more failed dial: the wait doubled each time and
// nothing reset it. An external tester measured the consequence on a real
// deployment — the anchor restarted, and the pure-outbound member was
// unreachable for 15-18 seconds while it waited out a backoff it had
// accumulated long before.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/mesh"
)

// endedError has the shape the mesh package returns when an established
// join connection ends: the class on the outside, the cause one Unwrap in.
type endedError struct{ cause error }

func (e endedError) Error() string { return mesh.ErrRelayJoinEnded.Error() + ": " + e.cause.Error() }
func (e endedError) Unwrap() error { return e.cause }

func (e endedError) Is(target error) bool { return target == mesh.ErrRelayJoinEnded }

// TestTheTrunkRetryTellsAFailedDialFromAnEndedConnection pins the decision
// itself, one call at a time.
func TestTheTrunkRetryTellsAFailedDialFromAnEndedConnection(t *testing.T) {
	t.Parallel()
	const initial = 2 * time.Second
	dial := errors.New("mesh: dial: connection refused")
	ended := endedError{cause: io.EOF}

	cases := []struct {
		name      string
		err       error
		backoff   time.Duration
		wantWait  time.Duration
		wantNext  time.Duration
		wantEnded bool
	}{
		{"a failed dial waits the accumulated backoff and grows it",
			dial, 2 * time.Second, 2 * time.Second, 4 * time.Second, false},
		{"a failed dial keeps growing",
			dial, 16 * time.Second, 16 * time.Second, 32 * time.Second, false},
		{"a failed dial stops at the cap",
			dial, 32 * time.Second, 32 * time.Second, 32 * time.Second, false},
		{"an ended connection waits the initial interval and drops the backoff",
			ended, 32 * time.Second, initial, initial, true},
		{"an ended connection after a quiet life is the same event",
			ended, initial, initial, initial, true},
		{"a nil outcome is a failed dial, never an ended connection",
			nil, initial, initial, 4 * time.Second, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wait, next, ended := relayTrunkRetry(c.err, c.backoff, initial)
			if wait != c.wantWait || next != c.wantNext || ended != c.wantEnded {
				t.Fatalf("after %v with backoff %s: wait %s, next %s, ended %v; want wait %s, next %s, ended %v",
					c.err, c.backoff, wait, next, ended, c.wantWait, c.wantNext, c.wantEnded)
			}
		})
	}
}

// TestTheJoinLoopDropsTheBackoffAfterAConnectionThatWorked drives the loop
// the product runs, with a scripted sequence of endings, and reads what it
// would have told the operator.
//
// The sequence is a member's life: two failed dials while the anchor is
// down, then three anchor restarts, then two more failed dials. The waits
// after the restarts must all be the initial interval, and the backoff
// after them must start over — not carry the failures from before, and not
// grow with each restart.
func TestTheJoinLoopDropsTheBackoffAfterAConnectionThatWorked(t *testing.T) {
	t.Parallel()
	dial := errors.New("mesh: dial: connection refused")
	ended := endedError{cause: errors.New("connection reset by peer")}
	outcomes := []error{dial, dial, ended, ended, ended, dial, dial}
	want := []string{
		"relay trunk join failed (mesh: dial: connection refused); retrying in 1ms\n",
		"relay trunk join failed (mesh: dial: connection refused); retrying in 2ms\n",
		"relay trunk connection ended (connection reset by peer); reconnecting in 1ms\n",
		"relay trunk connection ended (connection reset by peer); reconnecting in 1ms\n",
		"relay trunk connection ended (connection reset by peer); reconnecting in 1ms\n",
		"relay trunk join failed (mesh: dial: connection refused); retrying in 1ms\n",
		"relay trunk join failed (mesh: dial: connection refused); retrying in 2ms\n",
	}
	n := len(outcomes)

	logs := make(chan string, n+1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go joinRelayTrunkLoop(ctx, time.Millisecond,
		// The sequence is read by the loop's own goroutine only.
		func() error {
			if len(outcomes) == 0 {
				<-ctx.Done()
				return ctx.Err()
			}
			err := outcomes[0]
			outcomes = outcomes[1:]
			return err
		},
		func(format string, args ...any) { logs <- fmt.Sprintf(format, args...) },
	)

	var got []string
	for len(got) < n {
		select {
		case line := <-logs:
			got = append(got, line)
		case <-time.After(10 * time.Second):
			t.Fatalf("the loop logged %d line(s), want %d:\n%s", len(got), n, strings.Join(got, ""))
		}
	}
	cancel()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the loop does not wait the way an operator should read it:\n got:\n%s\nwant:\n%s",
			strings.Join(got, ""), strings.Join(want, ""))
	}
}
