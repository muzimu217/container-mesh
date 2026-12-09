// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package identity_test

// The team credential contract: a team assignment is an account-SIGNED
// statement that a device belongs to a team. Tampering with any signed
// field — above all the TeamID — invalidates it, and an assignment from a
// different account never verifies.

import (
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

func teamTestAccount(t *testing.T) *identity.Account {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	return acc
}

func teamTestAssignment(t *testing.T, acc *identity.Account, teamID, deviceID string) *identity.TeamAssignment {
	t.Helper()
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     teamID,
		AccountPub: acc.PublicKey(),
		DeviceID:   identity.DeviceID(deviceID),
		IssuedAt:   time.Now().UTC(),
	}
	if err := acc.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}
	return ta
}

// TestTeamAssignmentVerifies pins the happy path: an account-signed
// assignment verifies.
func TestTeamAssignmentVerifies(t *testing.T) {
	acc := teamTestAccount(t)
	ta := teamTestAssignment(t, acc, "team-abc", "0123456789abcdef")
	if err := ta.Verify(); err != nil {
		t.Fatalf("a valid signed assignment was rejected: %v", err)
	}
}

// TestTamperedTeamIDInvalidatesAssignment pins THE security property: a
// captured assignment whose TeamID is edited must not verify — a device
// cannot be moved between teams by editing the record.
func TestTamperedTeamIDInvalidatesAssignment(t *testing.T) {
	acc := teamTestAccount(t)
	ta := teamTestAssignment(t, acc, "team-alpha", "0123456789abcdef")
	ta2 := *ta
	ta2.TeamID = "team-beta"
	if err := ta2.Verify(); err == nil {
		t.Fatal("a forged team assignment (edited TeamID) verified")
	}
	// The same holds for a tampered device: the signature must cover who
	// is being assigned, not only where.
	ta3 := *ta
	ta3.DeviceID = "ffffffffffffffff"
	if err := ta3.Verify(); err == nil {
		t.Fatal("a forged team assignment (edited DeviceID) verified")
	}
}

// TestAssignmentFromAnotherAccountIsRefused pins the account-scoping rule:
// an assignment signed by account B does not become valid by claiming
// account A's ID — the embedded public key must derive the claimed ID.
func TestAssignmentFromAnotherAccountIsRefused(t *testing.T) {
	accA := teamTestAccount(t)
	accB := teamTestAccount(t)
	// Signed by B, but claiming A's identity: refuse.
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     "team-x",
		AccountPub: accB.PublicKey(),
		DeviceID:   identity.DeviceID("0123456789abcdef"),
		IssuedAt:   time.Now().UTC(),
	}
	if err := accB.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}
	ta.AccountID = accA.ID()
	if err := ta.Verify(); err == nil {
		t.Fatal("an assignment that claims another account's ID verified")
	}
}

// TestTeamAssignmentIsStandalone pins the Delegation-pattern property: the
// assignment verifies with no roster and no account file — only the bytes
// in the record itself.
func TestTeamAssignmentIsStandalone(t *testing.T) {
	acc := teamTestAccount(t)
	ta := teamTestAssignment(t, acc, "team-solo", "abcdef0123456789")
	// Verify reads only the embedded key + signature; nothing else loaded.
	if err := ta.Verify(); err != nil {
		t.Fatalf("a standalone assignment did not verify: %v", err)
	}
}
