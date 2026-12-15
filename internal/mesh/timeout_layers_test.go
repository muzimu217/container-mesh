// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"testing"
	"time"
)

// The timeout constants are layered: an inner step must give up inside
// the window of the phase that carries it, or the outer window is
// unreachable and the failure it was chosen for never surfaces. Each
// test below pins one relation of that layering. They are constant-level
// on purpose — pure arithmetic against the product's own constants, so
// they cannot fail because of load — and every relation is STRICT (or
// explicitly "<=" where the two numbers are designed to meet), because
// an "!=" or a single shared number pins nothing about order.
//
// The dial chain (transport < base < budget) lives in
// dial_budget_test.go, with the history of why the order is the rule.

// TestKeepAliveBeatsTheIdleTimeout pins quicKeepAlivePeriod <
// quicMaxIdleTimeout: the keep-alive is what resets the idle clock, so it
// must fire before the ceiling it protects. With the keep-alive at or past
// quicMaxIdleTimeout, a healthy-but-idle session — an exec command thinking
// before its first output, a listener waiting for work — looks dead to
// quic-go and is closed under the caller.
func TestKeepAliveBeatsTheIdleTimeout(t *testing.T) {
	if quicKeepAlivePeriod >= quicMaxIdleTimeout {
		t.Fatalf("the keep-alive period is %s, not shorter than the %s idle "+
			"timeout it resets: an idle session would be closed before its "+
			"keep-alive could keep it",
			quicKeepAlivePeriod, quicMaxIdleTimeout)
	}
}

// TestTeardownReaperIsFinerThanItsGrace pins relayTeardownPoll <
// relayTeardownGrace: the flow reaper resets the grace clock only on a
// poll tick, so a poll coarser than the grace lets a flow that RESUMED be
// force-closed anyway — its clock ran out one tick before anyone looked.
// The poll must be strictly finer than the grace it serves.
func TestTeardownReaperIsFinerThanItsGrace(t *testing.T) {
	if relayTeardownPoll >= relayTeardownGrace {
		t.Fatalf("the teardown poll is %s, not shorter than the %s grace it "+
			"re-arms: a flow that resumed could be torn down before the reaper "+
			"noticed the movement",
			relayTeardownPoll, relayTeardownGrace)
	}
}

// TestTeardownGraceNeverOutlivesTheTransportIdleCeiling pins
// relayTeardownGrace <= quicMaxIdleTimeout: the second direction the grace
// waits for rides a QUIC session, and quic-go closes that session after
// quicMaxIdleTimeout of silence, grace or no grace. A grace longer than
// the transport's own ceiling is unreachable — the transport ends the
// wait first, with a different failure than the one the teardown path was
// built to produce.
func TestTeardownGraceNeverOutlivesTheTransportIdleCeiling(t *testing.T) {
	if relayTeardownGrace > quicMaxIdleTimeout {
		t.Fatalf("the teardown grace is %s, longer than the %s transport idle "+
			"ceiling: the transport would close the session before the grace "+
			"could expire",
			relayTeardownGrace, quicMaxIdleTimeout)
	}
}

// TestTheTargetDialNeverOutlivesTheAnswerWindow pins relayTargetDialTimeout
// <= relayHandshakeTimeout: the requester reads the trunk's answer under a
// relayHandshakeTimeout read deadline, so a dial bound longer than that
// holds a relay slot for time nobody can be told about — the requester has
// already given up. The dial bound is designed to MEET the answer window
// (same 30 s), which is why the pin is <= and not <.
func TestTheTargetDialNeverOutlivesTheAnswerWindow(t *testing.T) {
	if relayTargetDialTimeout > relayHandshakeTimeout {
		t.Fatalf("the target dial bound is %s, longer than the %s answer window "+
			"the requester reads under: a sluggish dial would hold a relay slot "+
			"past the moment the requester gave up",
			relayTargetDialTimeout, relayHandshakeTimeout)
	}
}

// TestTheJoinerSendFitsInsideTheHandshakeWindows pins relayJoinSendTimeout
// below every window it can be answered inside: a control-record write to
// a joiner must finish strictly inside the end-to-end handshake window
// (relayHandshakeTimeout), the target dial's budget (relayTargetDialTimeout)
// and the dial budget (dialBudget). At or past any of them, a frozen
// joiner's write is still running after every party that could read it
// has moved on — it costs a slot for nothing.
func TestTheJoinerSendFitsInsideTheHandshakeWindows(t *testing.T) {
	if relayJoinSendTimeout >= relayHandshakeTimeout {
		t.Fatalf("the joiner send timeout is %s, not shorter than the %s handshake "+
			"window: the write would outlive the peer that waits for it",
			relayJoinSendTimeout, relayHandshakeTimeout)
	}
	if relayJoinSendTimeout >= relayTargetDialTimeout {
		t.Fatalf("the joiner send timeout is %s, not shorter than the %s target "+
			"dial bound: a frozen joiner would hold the request as long as the "+
			"dial itself",
			relayJoinSendTimeout, relayTargetDialTimeout)
	}
	if relayJoinSendTimeout >= dialBudget {
		t.Fatalf("the joiner send timeout is %s, not shorter than the %s dial "+
			"budget: a frozen joiner would cost the teardown minutes, not seconds",
			relayJoinSendTimeout, dialBudget)
	}
}

// TestTheListenerHelloFitsInsideTheDialBudget pins helloTimeout <
// dialBudget: the listener's hello wait is the inner step of a direct
// dial, the caller's budget the ceiling on the whole attempt. A hello wait
// at or past the budget is unreachable — the caller's context cancels the
// attempt while the listener is still legitimately waiting, and the
// failure reads as the caller's, not the listener's.
func TestTheListenerHelloFitsInsideTheDialBudget(t *testing.T) {
	if helloTimeout >= dialBudget {
		t.Fatalf("the listener hello timeout is %s, not shorter than the %s dial "+
			"budget: the caller's budget would cancel the attempt while the "+
			"listener was still waiting for the hello",
			helloTimeout, dialBudget)
	}
}

// TestTheExecWaitFitsInsideTheDialBudget pins execRequestTimeout <
// dialBudget: the handler's wait for the request line is an inner step of
// the same attempt whose setup runs under the dial budget, so the
// handler's give-up must come first. Past the budget, an opened-but-silent
// session would hold its handler longer than the whole connection is
// allowed to take to build.
func TestTheExecWaitFitsInsideTheDialBudget(t *testing.T) {
	if execRequestTimeout >= dialBudget {
		t.Fatalf("the exec request wait is %s, not shorter than the %s dial "+
			"budget: an opened-but-silent exec session would hold its handler "+
			"longer than the connection is allowed to take to build",
			execRequestTimeout, dialBudget)
	}
}

// TestPingLossIsDefinedByOneSecond pins pingReplyTimeout's VALUE. There is
// no neighbour to order it against — it is not a phase of any outer window
// — but the number is still a contract: it IS the definition of loss for
// cmesh ping. Every lost/received count ever printed was measured against
// this one second, so changing it silently redefines the meaning of every
// ping result. A change belongs in a review note, not in a silent edit.
func TestPingLossIsDefinedByOneSecond(t *testing.T) {
	if pingReplyTimeout != time.Second {
		t.Fatalf("pingReplyTimeout is %s, want 1s: this constant IS the loss "+
			"definition for ping — a change redefines every count ever measured "+
			"against it and must be made deliberately",
			pingReplyTimeout)
	}
}
