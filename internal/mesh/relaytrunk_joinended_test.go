// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// deadResolver answers every key lookup with a failure. The relay dial asks
// the resolver for the trunk's key before any packet leaves
// (DialRelaySession), so this is a join that never connects — at once, and
// for a reason nothing can race away.
type deadResolver struct{}

func (deadResolver) KeyFor(identity.DeviceID) (ed25519.PublicKey, error) {
	return nil, errors.New("mesh: the test resolver knows no member")
}

// TestAJoinThatNeverConnectedIsNotAnEndedConnection pins one half of the
// ErrRelayJoinEnded class: a dial that never connected is a failure, not a
// connection that worked and then ended.
func TestAJoinThatNeverConnectedIsNotAnEndedConnection(t *testing.T) {
	f := newRelayFixture(t)
	err := JoinRelayTrunk(context.Background(), RelayJoinConfig{
		Device:    f.bob,
		Resolver:  deadResolver{},
		Trunk:     f.hub.ID(),
		Endpoints: []string{"127.0.0.1:1"},
	})
	if err == nil {
		t.Fatal("a join whose trunk key cannot be resolved returned nil")
	}
	if errors.Is(err, ErrRelayJoinEnded) {
		t.Fatalf("a join that never connected is classed as an ended connection: %v", err)
	}
}

// TestAJoinThatWorkedAndThenEndedSaysSo pins the other half: once the join
// record has gone out on the connection, the ending of that connection comes
// back in the ErrRelayJoinEnded class, with its cause still reachable.
//
// This is the event the member's retry loop has to tell from a failed dial.
// Until the class existed it could not, and an anchor restart was waited out
// with an accumulated backoff.
func TestAJoinThatWorkedAndThenEndedSaysSo(t *testing.T) {
	f := newRelayFixture(t)
	f.startHub(t, true)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := RelayJoinConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Trunk:     f.hub.ID(),
		Endpoints: []string{f.hubAddr},
	}
	// JoinRelayTrunk does not retry, so the dial is repeated here until it
	// lands, and the ending of the call that landed is the one read.
	// A dial that fails on the way is logged and redialed, never thrown
	// away.
	errs := make(chan error, 16)
	go func() {
		for {
			errs <- JoinRelayTrunk(ctx, cfg)
			select {
			case <-ctx.Done():
				return
			default:
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()

	deadline := time.Now().Add(30 * time.Second)
	for f.joiners.Count() == 0 {
		select {
		case err := <-errs:
			t.Logf("a join dial failed before the join landed: %v", err)
			continue
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the member never joined the trunk")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Anything still queued is the tail of a dial that failed BEFORE the
	// join landed; the next ending belongs to the established connection.
	for {
		select {
		case err := <-errs:
			t.Logf("an earlier dial's ending, not the established one's: %v", err)
			continue
		default:
		}
		break
	}

	// The trunk restarts: its listener closes, and with it the joiner's
	// connection.
	f.listener.Close()

	select {
	case err := <-errs:
		if !errors.Is(err, ErrRelayJoinEnded) {
			t.Fatalf("the ending of an established join connection is %v; want the %v class", err, ErrRelayJoinEnded)
		}
		if errors.Unwrap(err) == nil {
			t.Fatalf("the ended connection's error carries no cause: %v", err)
		}
		t.Logf("the established join ended with: %v (cause: %v)", err, errors.Unwrap(err))
	case <-time.After(20 * time.Second):
		t.Fatal("the joiner never noticed that its connection ended")
	}
}
