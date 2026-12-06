// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// The fixture-side join: one helper for every test that needs a member
// connected to a relay trunk, with the retry the product itself refuses
// to do.

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// dialJoinUntilJoined dials the trunk from a member until the fixture's
// own join condition holds, then leaves the connection serving.
//
// JoinRelayTrunk DOES NOT RETRY BY ITSELF — its own comment says the
// retry is the caller's job, because the caller knows whether a failure
// is worth retrying. The fixtures here used to dial ONCE and throw the
// error away (`_ = JoinRelayTrunk(...)`). That is a caller failing
// silently, and under a -race run on a loaded machine one starved
// handshake — the dial budget is thirty seconds (quicHandshakeTimeout
// plus a ten-second margin, direct.go) — was enough: the dial died,
// nothing said so, and the poll
// below waited out its whole 45-60 second budget for a join that was
// never coming. Three gate runs were lost to exactly that shape
// (rounds 108, 110, 111), also because the fixtures logged nothing:
// the failure said "never joined" without ever saying WHY no join ever
// came. The helper redials with a short backoff until the join
// condition holds or the wait budget lapses, and every failed dial is
// handed to the TEST goroutine, which logs it. (The join goroutine
// itself must not log: a t.Logf from a goroutine that can outlive the
// test panics the suite.) A redial while the fixture is mid-test is the
// connection recovering, not a second join: the trunk routes to the
// member over whatever leg is currently established.
func dialJoinUntilJoined(t *testing.T, wait time.Duration, joined func() bool, cfg RelayJoinConfig) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	dials := make(chan string, 256)
	go func() {
		backoff := 100 * time.Millisecond
		for {
			err := JoinRelayTrunk(ctx, cfg)
			select {
			case <-ctx.Done():
				// The test ended; the reason the last dial failed no
				// longer matters to anyone.
				return
			default:
			}
			// JoinRelayTrunk never returns nil. An established
			// connection that ended comes back in the ErrRelayJoinEnded
			// class, with its cause one Unwrap in; anything else is the
			// dial, or the join itself, failing.
			why := fmt.Sprintf("the join dial failed: %v", err)
			if errors.Is(err, ErrRelayJoinEnded) {
				why = fmt.Sprintf("the join connection ended (%v)", errors.Unwrap(err))
			}
			select {
			case dials <- fmt.Sprintf("%s — redialing in %s", why, backoff):
			default:
			}
			if joined() {
				return
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if backoff < 2*time.Second {
				backoff *= 2
			}
		}
	}()

	deadline := time.Now().Add(wait)
	for !joined() {
		select {
		case msg := <-dials:
			t.Log(msg)
		default:
		}
		if time.Now().After(deadline) {
			// One last drain, so the reasons are on the record before
			// the failure is.
			for {
				select {
				case msg := <-dials:
					t.Log(msg)
					continue
				default:
				}
				break
			}
			t.Fatal("the target never joined the trunk; every failed dial is logged above")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// flakyResolver fails the FIRST key lookup and answers from the real
// roster after it. It turns "a dial failed once" into a DETERMINISTIC
// staging: the join's very first step (DialRelaySession asks the
// resolver for the trunk's key before any packet is sent) fails fast
// and for a reason nothing can race away — no dead port, no timing
// window, no reliance on how fast a refused UDP dial errors out.
//
// The mutex is not decoration: join attempt one and join attempt two
// run in different goroutines (the redial), and the race detector sees
// exactly that.
type flakyResolver struct {
	mu     sync.Mutex
	inner  MemberResolver
	failed bool
}

func (r *flakyResolver) KeyFor(id identity.DeviceID) (ed25519.PublicKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.failed {
		r.failed = true
		return nil, errors.New("the resolver's first answer is an error")
	}
	return r.inner.KeyFor(id)
}

// TestTheJoinFixtureRedialsWhenTheFirstDialFails pins the helper against
// the failure that cost three gate runs.
//
// The real failures were never reproducible on demand — they needed a
// loaded machine to starve a handshake past its budget. They can be
// STAGED deterministically, though: the first join attempt's very first
// step — asking the resolver for the trunk's key (DialRelaySession,
// before a packet goes out) — is made to fail, so the join DIES before
// any packet is sent and no handshake retransmit can save it. Only a
// redial can land. A single-dial fixture cannot pass this test: the
// deadline message carries the failed dial's reason, which is the
// other thing the old fixtures lost.
func TestTheJoinFixtureRedialsWhenTheFirstDialFails(t *testing.T) {
	f := newBigFileFixture(t)
	f.startHub(t)

	// The first lookup fails, the rest answer from the real roster.
	resolver := &flakyResolver{inner: MemberListAdapter{List: f.members}}

	sessions := make(chan Session, 4)
	dialJoinUntilJoined(t, 60*time.Second, func() bool { return f.joiners.Count() > 0 }, RelayJoinConfig{
		Device:    f.bob,
		Resolver:  resolver,
		Trunk:     f.hub.ID(),
		Endpoints: []string{f.hubAddr},
		OnSession: func(sess Session, requester identity.DeviceID, kind string) error {
			sessions <- sess
			return nil
		},
	})

	// dialJoinUntilJoined returns only once the join holds, so reaching
	// this line at all means the retry landed. The assertion is stated
	// anyway, because the helper's contract is the trunk's joiners
	// table, not a private variable.
	if f.joiners.Count() == 0 {
		t.Fatal("the join landed but the trunk's joiners table stayed empty")
	}
}
