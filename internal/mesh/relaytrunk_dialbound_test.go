// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// The trunk's slot must not be hostage to a target leg that cannot be
// opened.
//
// ★ THE DEFECT (the M5-1 remainder; the slot-leak half was fixed in
// dcb3ba4, the open-stream half was not). The production serving path
// (serveRequester, relaytrunk.go) hands ServeRequesterWithFirstFormat
// context.Background(), and the FIRST thing the served request does with
// that context is dial the target. When the target is a JOINER, that dial
// is conn.OpenStreamSync on the member's join connection — and quic-go
// puts NO ceiling of its own on a stream-open that waits for credit: a
// joiner whose reads have stalled (its handlers gone, its flow-control
// credit spent) never completes the open, so the request's slot — one of
// the trunk's DefaultRelayMaxStreams (20) — is held forever. A few frozen
// members drain the whole quota, and every later relay to ANYONE is
// refused with the quota class while the trunk carries nothing at all.
//
// The dial is a SETUP step, not the relay: the caller's context is also
// the RELAY's lifetime (the serve waits on it after the splice starts, to
// tear the flow down when it ends). So the bound belongs on the dial
// alone — a caller that bounded the whole serve would cut healthy,
// long-running relays off mid-transfer. That is the shape the fix takes:
// the dial phase carries its own named budget, the relay's lifetime stays
// with the caller's context.
//
// ★ THE GUARD drives the production entry point with the production call
// shape (context.Background(), a joiner table), the way
// TestTheProductionPathDoesNotAdoptAFlowAfterTheTeardown does for the
// stopping guard — a test of openFlow would pass whether or not this
// defect exists, because openFlow is not what the listener calls.
//
// The frozen joiner's opener is OpenStreamSync's exact shape on a jammed
// connection: it returns only when the context gives up. Before the fix
// nothing gives up, and the guard goes red on its own budget (below).

import (
	"bufio"
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/wire"
)

// TestASluggishTargetLegCannotHoldATrunkSlotForever walks the defect: one
// request whose target's leg never opens must come back within the dial
// budget with its slot returned, and the next request must be able to use
// that slot.
func TestASluggishTargetLegCannotHoldATrunkSlotForever(t *testing.T) {
	f := newTrunkFixture(t)

	joiners := NewJoinerTable()
	// The FROZEN member: joined, reachable, but its join connection is
	// jammed — the stream the trunk opens never gets its credit, and
	// OpenStreamSync returns only when its context does.
	joiners.Add(&TrunkJoiner{
		Device: f.bob.ID(),
		sess:   newTargetSession(),
		open: func(ctx context.Context) (Session, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})

	trunk, err := NewRelayTrunk(RelayTrunkConfig{
		Self:    f.hub.ID(),
		Members: MemberListAdapter{List: f.members},
		Enabled: true,
		Joiners: joiners,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The request, exactly as serveRequester carries it: the open record
	// is read by the listener, and the SERVE gets context.Background().
	from, to := f.alice.ID(), f.bob.ID()
	rec := relayRecord{Type: uint8(wire.FrameMeshRelayOpen), From: from, To: to, Kind: KindPing, Hops: 1}
	var buf bytes.Buffer
	if err := writeRelayRecordAs(&buf, rec, RelaySpliceFormatBinary); err != nil {
		t.Fatal(err)
	}
	req := &openRecordSession{silentSession: newRequesterSession(), first: buf.Bytes()}
	done := make(chan error, 1)
	go func() {
		done <- trunk.ServeRequesterWithFirstFormat(context.Background(), req, joiners, bufio.NewReader(req), &rec, RelaySpliceFormatBinary)
	}()

	// The request gets PAST the authorization and the quota — that is the
	// defect's precondition: the slot is now held by a dial that cannot
	// finish. Without this, a refusal earlier in the path would make the
	// guard green for the wrong reason.
	slotDeadline := time.Now().Add(10 * time.Second)
	for trunk.FlowCount() == 0 {
		if time.Now().After(slotDeadline) {
			t.Fatal("the request never took a slot; the guard is not exercising the dial")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// ★ THE BUDGET is the guard's own, fixed, NOT derived from the
	// product's dial constant: a mutation that inflates that constant
	// must push THIS test red, not just move its deadline out with it.
	// It sits above the product budget (30 s, the relay handshake class)
	// with margin, and far below forever.
	const guardBudget = 45 * time.Second
	var serveErr error
	select {
	case serveErr = <-done:
	case <-time.After(guardBudget):
		t.Fatalf("★ THE DEFECT: the serve never came back from a target leg that never "+
			"opened — the dial has no bound, so the request holds 1 of the trunk's %d "+
			"slots forever, and enough frozen members refuse every later relay",
			DefaultRelayMaxStreams)
	}
	if serveErr == nil {
		t.Fatal("the serve returned without an error; a target leg that never opened must fail the request, not grant it")
	}

	// The slot came home with the failure.
	if n := trunk.FlowCount(); n != 0 {
		t.Fatalf("the failed request still holds %d slot(s); a dial that gave up must release its reservation", n)
	}

	// The trunk is still usable: the same member, REJOINED with a healthy
	// connection, gets served — the slot the frozen dial gave up is taken
	// again by a request that works.
	joiners.Add(&TrunkJoiner{
		Device: f.bob.ID(),
		sess:   newTargetSession(),
		open: func(ctx context.Context) (Session, error) {
			return newTargetSession(), nil
		},
	})
	rec2 := rec
	var buf2 bytes.Buffer
	if err := writeRelayRecordAs(&buf2, rec2, RelaySpliceFormatBinary); err != nil {
		t.Fatal(err)
	}
	req2 := &openRecordSession{silentSession: newRequesterSession(), first: buf2.Bytes()}
	served2 := make(chan error, 1)
	go func() {
		served2 <- trunk.ServeRequesterWithFirstFormat(context.Background(), req2, joiners, bufio.NewReader(req2), &rec2, RelaySpliceFormatBinary)
	}()

	healthyDeadline := time.Now().Add(10 * time.Second)
	for trunk.FlowCount() == 0 {
		if time.Now().After(healthyDeadline) {
			t.Fatal("the follow-up request never took a slot: the trunk is not serving relays after a frozen dial gave up")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The follow-up flow is live; end it the way shutdown does, and the
	// serve must come back instead of waiting on it forever.
	trunk.Shutdown()
	select {
	case err := <-served2:
		if err == nil {
			t.Log("the follow-up serve returned cleanly with the shutdown")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the follow-up serve never returned after Shutdown()")
	}
}
