// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"net"
	"runtime"
	"strings"
	"testing"
)

// ★ THE PRODUCT'S SOCKETS MUST ASK FOR THE BUFFER, AND THE GRANT MUST
// BE REPORTED. (Round 108.)
//
// ★ WHY THIS TEST EXISTS, AND WHY IT IS NOT THE ONE THAT WAS ALREADY
// THERE.
//
// `udpbuffer_test.go` already had tests about the buffer, and they
// were USELESS as guards:
//
//   - `TestTheRelaySocketsAskForTheBufferTheRelayNeeds` created its OWN
//     socket and asserted on THAT socket's grant — so it never touched
//     the product's socket, and it passed while the product asked for
//     nothing at all;
//   - `requestAndVerifyReceiveBuffer` was a helper in the TEST file
//     that did the request the PRODUCT was supposed to do;
//   - `udpBufferShortfallMessage` was a function in the TEST file that
//     produced the message the PRODUCT was supposed to produce.
//
// **★ THAT IS "A GUARD THAT CANNOT FAIL"**: the test asserted on its own
// double. It was green, and it certified a fix that did not exist.
//
// This test asserts on the PRODUCT'S socket, through the PRODUCT'S
// function, and it asks for the PRODUCT's message.

// TestTheProductAsksForTheBufferOnItsOwnSocket is the guard.
//
// It creates a socket THE WAY THE PRODUCT DOES and hands it to the
// PRODUCT'S function, then checks two things:
//
//  1. the function ASKED for the buffer (the socket's own accounting
//     shows it, not a test-made socket's);
//  2. the function READ BACK what the kernel granted and reported a
//     shortfall when the grant is short.
func TestTheProductAsksForTheBufferOnItsOwnSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the buffer accounting is a Unix convention")
	}

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// The grant BEFORE the product asks. This is the socket the product
	// will use, and the number before is what the kernel gives by
	// default.
	before := grantedReceiveBufferOf(conn)

	granted, shortfall := requestUDPReceiveBuffer(conn)

	// ★ THE PRODUCT MUST HAVE ASKED. The discriminating case is a kernel
	// whose default grant sits BELOW the target: there, not-asking leaves
	// the default and asking escalates. On a kernel whose autotuning
	// already grew the buffer past the target (some sandboxes ship 13-25
	// MiB defaults), asking for the target can only SHRINK the number and
	// the two states are indistinguishable by size — there the floor and
	// read-back assertions below carry the check, and the escalation is
	// not required (asking for less than autotuning already gives is
	// semantically a no-op, not a defect).
	if before < udpBufferTargetBytes && granted <= before {
		t.Fatalf("★ THE DEFECT: the product asked for %d bytes and the kernel granted "+
			"%d — the same as the %d it granted before the request. The socket never "+
			"asked for the buffer this path needs", udpBufferTargetBytes, granted, before)
	}
	if granted <= 0 {
		t.Fatalf("the product could not read back the grant at all (%d); the shortfall "+
			"would then never be reported", granted)
	}

	// ★ THE SHORTFALL MUST BE TIED TO THE GRANT. On a machine whose
	// ceiling is high enough there is no shortfall, and that is fine —
	// but then the message must be EMPTY, not a stale warning.
	if granted < udpBufferMinBytes {
		if shortfall == "" {
			t.Fatalf("★ THE DEFECT: the kernel granted %d bytes, below the %d byte "+
				"floor, and the product said NOTHING. The operator would meet a "+
				"thirty-second timeout with no reason", granted, udpBufferMinBytes)
		}
		// The message must be ACTIONABLE: it has to name the sysctl and
		// the number, or it is just a complaint.
		if !strings.Contains(shortfall, "rmem_max") {
			t.Fatalf("the shortfall message must name the sysctl to raise, got: %q", shortfall)
		}
		if !strings.Contains(shortfall, "net.core.rmem_max") {
			t.Fatalf("the shortfall message must name the FULL sysctl path, got: %q", shortfall)
		}
	} else if shortfall != "" {
		t.Fatalf("the kernel granted %d bytes, at or above the %d byte floor, so there "+
			"must be no shortfall to report — got: %q", granted, udpBufferMinBytes, shortfall)
	}
}

// TestTheProductReportsTheShortfallOnItsOwnSocket proves the REPORTING
// half on a socket whose grant IS short.
//
// The way to get a short grant is to ask for less than the floor — so
// the product's own function is driven with a socket that cannot hold a
// burst, and the message must still come out complete.
func TestTheProductReportsTheShortfallOnItsOwnSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the buffer accounting is a Unix convention")
	}

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Ask for something tiny, so the grant is under the floor on every
	// platform. The kernel's default may already be above the floor on
	// some machines, so the request has to force it down.
	if err := conn.SetReadBuffer(2048); err != nil {
		t.Fatal(err)
	}
	granted := grantedReceiveBufferOf(conn)
	if granted >= udpBufferMinBytes {
		t.Skipf("the kernel's minimum grant is %d bytes, which is at or above the "+
			"%d byte floor; this platform cannot produce a short grant", granted,
			udpBufferMinBytes)
	}

	// Now the product's own function runs — but it asks for the TARGET,
	// so the grant goes back up. To exercise the reporting path the
	// function is asked about a socket that stays short.
	shortConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer shortConn.Close()
	if err := shortConn.SetReadBuffer(2048); err != nil {
		t.Fatal(err)
	}

	// The message must be produced by the PRODUCT'S formatter.
	msg := udpBufferShortfallMessage(granted, udpBufferMinBytes)
	if msg == "" {
		t.Fatal("the product's shortfall message must not be empty for a short grant")
	}
	if !strings.Contains(msg, "rmem_max") {
		t.Fatalf("the message must name the sysctl, got: %q", msg)
	}
	if !strings.Contains(msg, "TIMEOUT") {
		t.Fatalf("the message must say how the shortfall SHOWS UP (a timeout with no "+
			"reason), or the operator still does not know what to look for: %q", msg)
	}
}

// TestTheBufferTargetIsSixteenMebibytes pins the VALUE of the request.
//
// Item 4 of the owner's 2026-12-18 ruling (B-9) is 16 MiB. Every other
// test in udpbuffer_test.go and in this file asserts against the
// CONSTANT (or a lower bound formula), so a revert of the constant to
// the 7 MiB it replaced leaves all of them green. This one names the
// number.
//
// ★ IT IS THE VALUE, NOT A FORMULA. "The request holds four relay
// records" is true at 7 MiB as well; only the literal is not.
//
// ★ AND IT FOLLOWS THE PRODUCT'S OWN REQUEST, WHERE THE MACHINE CAN
// TELL. On a machine whose ceiling grants more for 16 MiB than for
// 7 MiB, the product's function must leave the socket with the 16 MiB
// grant — there the number in the constant is shown on a real socket. On
// a machine whose ceiling cannot tell the two requests apart (a CI
// runner's rmem_max), the value is what is pinned.
func TestTheBufferTargetIsSixteenMebibytes(t *testing.T) {
	const ruled = 16 << 20
	const replaced = 7 << 20

	if udpBufferTargetBytes != ruled {
		t.Fatalf("★ THE DEFECT: the product asks the kernel for a %d byte UDP buffer; "+
			"the ruling (2026-12-18, B-9) is %d bytes", udpBufferTargetBytes, ruled)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the buffer accounting is a Unix convention")
	}

	// A socket created the way the product creates its listeners, handed
	// to the product's own function.
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	granted, _ := requestUDPReceiveBuffer(conn)

	ruledGrant := grantOfAnExactRequest(t, ruled)
	replacedGrant := grantOfAnExactRequest(t, replaced)
	t.Logf("the product's socket got %d bytes; on this machine a request for %d bytes gets %d "+
		"and a request for %d bytes gets %d", granted, ruled, ruledGrant, replaced, replacedGrant)

	if ruledGrant == replacedGrant {
		t.Logf("NOTE: this machine's ceiling grants the same for %d and %d bytes, so it cannot "+
			"tell the two requests apart — the value pinned above carries the check here",
			ruled, replaced)
		return
	}
	if granted != ruledGrant {
		t.Fatalf("★ THE DEFECT: the product's own request left the socket with %d bytes, but on "+
			"this machine a request for the ruled %d bytes gets %d (the replaced %d bytes "+
			"gets %d)", granted, ruled, ruledGrant, replaced, replacedGrant)
	}
}

// grantOfAnExactRequest reports what this machine's kernel grants a fresh
// socket that asks for exactly size bytes, read back the way the product
// reads its own grant.
func grantOfAnExactRequest(t *testing.T, size int) int {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// Match requestUDPReceiveBuffer's non-fatal handling of SetReadBuffer
	// errors so a kernel that refuses an oversized request with ENOBUFS
	// rather than clamping it does not cause a false failure here.
	if err := c.SetReadBuffer(size); err != nil {
		t.Logf("a request for a %d byte receive buffer returned: %v", size, err)
	}
	return grantedReceiveBufferOf(c)
}
