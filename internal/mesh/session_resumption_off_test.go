// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"crypto/ed25519"
	"testing"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestProductionTLSKeepsSessionResumptionOff: the direct-link TLS config
// ships with every session-resumption surface explicitly off.
//
// A resumed TLS 1.3 handshake carries no certificate in either direction:
// the server's GetCertificate callback is never consulted, and the
// VerifyConnection identity pin never fires on either side. The pin is the
// ONLY authentication on a direct link, so a resumed handshake would be an
// unauthenticated link. Today the pin works because resumption cannot
// happen — deviceTLS ships no client session cache and issues no session
// tickets. When M5-16 introduces per-network SNI selection, this invariant
// must be re-established at the application layer BEFORE any cache is
// switched on; the measurement that motivates all of this is
// TestTLSResumptionWouldBypassTheIdentityPin.
func TestProductionTLSKeepsSessionResumptionOff(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := dev.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := deviceTLS(&cert, func(identity.DeviceID, ed25519.PublicKey) error {
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientSessionCache != nil {
		t.Fatalf("the direct-link TLS config sets a client session cache (%T): a resumed handshake would skip the identity pin", cfg.ClientSessionCache)
	}
	// The SERVER flag must stay FALSE: on a quic-go server config,
	// SessionTicketsDisabled panics every handshake under go1.27's
	// crypto/tls (SendSessionTicket returns bare nil where quic-go v0.55
	// needs either an event or the go1.24-era "session ticket keys
	// unavailable" error — measured: bench died with "crypto/tls bug:
	// where's my session ticket?" under go1.27.2 while CI on go1.24
	// stayed green). Resumption is gated on the CLIENT (no cache above);
	// the server's tickets are inert without one.
	if cfg.SessionTicketsDisabled {
		t.Fatal("the direct-link listener disables session tickets: on a quic-go server config that flag panics every handshake under go1.27's crypto/tls (the tripwire pins it false — resumption is gated client-side by the missing cache)")
	}
	if cfg.VerifyConnection == nil {
		t.Fatal("the identity pin (VerifyConnection) is missing from the direct-link TLS config")
	}
}
