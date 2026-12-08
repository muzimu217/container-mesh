// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestTheJoinConnectionKeepsItsStreamCreditWhenRelaysEnd is the ungated
// guard for the join connection's stream credit.
//
// ★ THE DEFECT. The join connection is long-lived, and every relayed
// session takes a fresh QUIC stream on it. quic-go grants a peer
// DefaultMaxIncomingStreams (100) streams, and the product's QUIC config
// does not raise it — on purpose, because the walk below is what holds
// the defect in place. A stream's credit comes back only when the stream
// is DELETED, and a stream is deleted only when BOTH of its halves are
// done. The member's send half ends with its handler (the half-close);
// the member's RECEIVE half ends only when somebody reads its end (an
// EOF) or cancels it — and the relayed session's handler may have
// returned long before the trunk's FIN arrived, leaving nobody to
// consume it. So every relay to one member spent one stream credit
// forever, and the hundred-and-first relay to that member failed with a
// thirty-second timeout that reads like a network fault.
// TestProfileTrunkTheJoinConnectionRunsOutOfStreamCredit is where the
// defect was measured; it stays gated because its rounds carry files.
// This guard is the same walk over ONE join connection on the cheapest
// relays there are — one ping, one echo, one clean end — so it runs
// every time.
//
// ★ THE FIX. When the trunk tears a flow down — gracefully or forced —
// it sends the member a RECEIPT on the join's CONTROL stream:
// FrameMeshRelayStreamDone, its payload naming the relayed session's
// QUIC stream id. The member's keepalive loop (which reads that stream
// anyway) looks the id up in the registry its accept loop filled and
// cancels that stream's receive side. CancelRead completes the stream,
// the deletion re-advertises MAX_STREAMS, and the credit comes home.
//
// ★ THE MIXED DEPLOYMENT. The receipt is a NEW record type, appended at
// the end of the enum, its id carried as DATA only, no version bump: an
// old member's join loop reads it as an unknown record and drops it, the
// way it drops every record it does not serve. Only the trunk sends the
// receipt, and only a new trunk knows how, so the direction is safe too.
//
// ★ THE MUTATION EXPERIMENT (the package's convention; see
// TestARevokedMemberLosesItsRelayFlowWithAnAbortNotAFin for the shape).
// The guard is only worth something if it goes red when the fix is
// undone. Two mutations, each a ONE-LINE edit in a SCRATCH COPY of the
// tree, never this repository; under either one, this test goes red at
// round 101 of 120 — the defect's shape exactly:
//
//	A. the trunk stops telling: internal/mesh/relaytrunk.go, in
//	   tearDownFlow, change
//	       `if flow.join != nil && flow.joinHasSID {`
//	   to
//	       `if false && flow.join != nil && flow.joinHasSID {`
//
//	B. the member stops listening: internal/mesh/relaytrunk.go, in
//	   joinRelayTrunkOnce's keepalive loop, change
//	       `if rec.Type == uint8(wire.FrameMeshRelayStreamDone) {`
//	   to
//	       `if false && rec.Type == uint8(wire.FrameMeshRelayStreamDone) {`
func TestTheJoinConnectionKeepsItsStreamCreditWhenRelaysEnd(t *testing.T) {
	f := newRelayFixture(t)
	f.startHub(t, true)

	// The target joins with a handler that reads ONE record, answers it,
	// and returns — the shape the defect lives in (see the handler
	// comment below for why the shape is load-bearing).
	endpoints := []string{f.hubAddr}
	dialJoinUntilJoined(t, 45*time.Second, func() bool { return f.joiners.Count() > 0 }, RelayJoinConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Trunk:     f.hub.ID(),
		Endpoints: endpoints,
		OnSession: func(sess Session, requester identity.DeviceID, kind string) error {
			// ★ THE HANDLER DOES NOT DRAIN. It reads exactly ONE record
			// (the ping), echoes it, and returns. The trunk's FIN for
			// this stream arrives right after the echo, and nobody on
			// the member is left to consume it — which is exactly what
			// the file handler does (it reads the declared body, acks,
			// and closes; the FIN stays unread) and what leaves the
			// stream uncompleted without the receipt.
			//
			// The shape is LOAD-BEARING, and the mutation experiment is
			// what proved it: a handler that echoes in a loop reads to
			// EOF on the round's hang-up, the EOF itself completes the
			// receive half, and the credit comes back all by itself —
			// under mutation A (trunk silent) such a walk stays green,
			// and the guard guards nothing. A handler that returns
			// BEFORE the stream's end is the difference.
			one := make([]byte, pingRecordSize)
			_ = sess.SetReadDeadline(time.Now().Add(30 * time.Second))
			if _, err := io.ReadFull(sess, one); err != nil {
				return err
			}
			_ = sess.SetReadDeadline(time.Time{})
			if _, err := sess.Write(one); err != nil {
				return err
			}
			return nil
		},
	})

	// quic-go's DefaultMaxIncomingStreams is 100, and the round count is
	// sized to cross that line with margin. Without the fix, round 101's
	// stream open on the join connection blocks until the trunk's answer
	// times out — the same shape the gated cell reports at the same
	// round.
	const rounds = 120
	ping := make([]byte, pingRecordSize)
	for i := 0; i < rounds; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		sess, err := dialRelayWithStallRetry(t, ctx, i+1, rounds, f, endpoints)
		if err != nil {
			cancel()
			t.Fatalf("round %d of %d failed: %v (the trunk had %d live flows; the join "+
				"connection had carried %d relayed sessions)", i+1, rounds, err, f.trunk.FlowCount(), i)
		}
		if _, err := sess.Write(ping); err != nil {
			cancel()
			t.Fatalf("round %d of %d: the ping could not be sent: %v", i+1, rounds, err)
		}
		echo := make([]byte, pingRecordSize)
		_ = sess.SetReadDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.ReadFull(sess, echo); err != nil {
			cancel()
			t.Fatalf("round %d of %d: the echo never came back: %v", i+1, rounds, err)
		}
		_ = sess.SetReadDeadline(time.Time{})
		if !bytes.Equal(echo, ping) {
			cancel()
			t.Fatalf("round %d of %d: the echo does not match the ping", i+1, rounds)
		}
		if err := sess.Close(); err != nil {
			cancel()
			t.Fatalf("round %d of %d: the relayed session did not close: %v", i+1, rounds, err)
		}
		cancel()
	}

	// The walk is over: the JOIN must have survived it, and no flow may
	// be left behind. A relay that ended must not take the connection's
	// membership with it, and it must not leave its flow — or its
	// stream slot — behind.
	if f.joiners.Count() != 1 {
		t.Fatalf("the join connection did not survive the walk: %d joiners left", f.joiners.Count())
	}
	deadline := time.Now().Add(10 * time.Second)
	for f.trunk.FlowCount() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the trunk still carries %d flows after the walk: a relay that ended "+
				"must not leave its flow behind", f.trunk.FlowCount())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// dialRelayWithStallRetry opens one relayed session, retrying a stalled
// HANDSHAKE a bounded number of times.
//
// ★ WHY THE RETRY EXISTS, AND WHY IT IS SAFE. Each round dials a FRESH
// QUIC connection to the trunk (DialRelaySession), and every fresh
// handshake carries the product's 15-second idle budget. Under a loaded
// gate machine the full package runs beside several other test processes,
// and one of those handshakes can stall past the budget — observed twice
// in full-package runs (rounds 86 and 90), both dying with the same
// quic-go signature "timeout: no recent network activity", while the
// same walk standalone passed 3/3 at sub-second pace. The stall is the
// machine, not the product.
//
// ★ IT CANNOT MASK THE DEFECT. The defect's signature is different and
// PERSISTENT: from round 101 the trunk's own answer times out ("read the
// trunk's answer: deadline exceeded"), because the spent stream credit
// never comes back — a retry re-dials and walks into the same wall. The
// handshake stall, by contrast, is per-connection: a fresh dial reaches
// the healthy in-process trunk. Three attempts, a short settle between
// them, and any other error class surfaces untouched.
func dialRelayWithStallRetry(t *testing.T, ctx context.Context, round, rounds int, f *relayFixture, endpoints []string) (Session, error) {
	t.Helper()
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		sess, err := OpenRelay(ctx, RelayRequesterConfig{
			Device:    f.alice,
			Resolver:  MemberListAdapter{List: f.members},
			Target:    f.bob.ID(),
			Kind:      KindPing,
			TargetKey: f.bob.PublicKey(),
			Relay:     f.hub.ID(),
			Dial: func(ctx context.Context, relay identity.DeviceID, eps []string) (Session, error) {
				link, err := DialRelaySession(ctx, f.alice, MemberListAdapter{List: f.members}, relay, endpoints)
				if err != nil {
					return nil, err
				}
				return link.Session(), nil
			},
		})
		if err == nil {
			return sess, nil
		}
		lastErr = err
		// Only the handshake-stall signature is absorbed. A grant refusal,
		// an auth failure, or the defect's own answer timeout surfaces
		// immediately — none of those recovers on a fresh dial.
		if !strings.Contains(fmt.Sprintf("%v", err), "no recent network activity") {
			return nil, err
		}
		if attempt < 3 {
			time.Sleep(250 * time.Millisecond)
		}
	}
	return nil, lastErr
}
