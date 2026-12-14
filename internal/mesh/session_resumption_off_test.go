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
	if !cfg.SessionTicketsDisabled {
		t.Fatal("the direct-link listener still issues session tickets: the pin lives only in VerifyConnection, and a resumed handshake never reaches it")
	}
	if cfg.VerifyConnection == nil {
		t.Fatal("the identity pin (VerifyConnection) is missing from the direct-link TLS config")
	}
}
