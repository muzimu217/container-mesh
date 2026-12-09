// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package identity

// The team (用户组) credential, MVP phase 1: auditable single-layer grouping.
//
// The rule that decides this file's shape: a device's team membership is
// NOT whatever the discovery node or an anchor-relayed MemberView says —
// it is what the ACCOUNT signed. A node that merely echoed a team field
// would let any anchor (or a tampered roster file) place devices into
// groups they were never assigned to. So membership travels as a
// TeamAssignment the account key signs, and anyone — node, member, panel —
// can verify it independently, exactly like Delegation.
//
// Team itself (TeamID + display Name) is registry state on the account
// owner's side: the TeamID is the stable identifier that the signed
// assignments reference, the Name is display-only and may be renamed
// without invalidating anything.

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrTeamBadSignature means the assignment was altered after signing,
	// or was signed by a key that is not the account key it claims.
	ErrTeamBadSignature = errors.New("identity: team assignment signature invalid")
)

// Team is one user group: a stable ID plus a display-only name.
type Team struct {
	// TeamID is the STABLE identifier. Renaming the team must never change
	// it: signed assignments reference this string, and a rename that
	// moved the ID would silently unassign every member.
	TeamID string `json:"team_id"`
	// Name is display-only. It may be changed freely.
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// TeamAssignment is the account's signed statement that one DEVICE belongs
// to one TEAM.
//
// The JSON shape is the credential's public half; the signature covers
// exactly these fields — one canonical form, one signature, one rule for
// everyone who checks it. AccountPub travels inside so the assignment can
// be verified standalone, without consulting the roster first (the
// Delegation pattern): the verifier still confirms the assignment speaks
// for the account it claims, by ID, before trusting its contents.
type TeamAssignment struct {
	// Version is the format version.
	Version int `json:"version"`
	// TeamID references the Team this assignment speaks of.
	TeamID string `json:"team_id"`
	// AccountID and AccountPub say which account the assignment speaks for.
	AccountID  DeviceID          `json:"account_id"`
	AccountPub ed25519.PublicKey `json:"account_pub"`
	// DeviceID is the device being placed into the team.
	DeviceID DeviceID `json:"device_id"`
	// IssuedAt records when the assignment was signed (audit trail).
	IssuedAt time.Time `json:"issued_at"`
	// Sig is the ACCOUNT's signature over the canonical form of the fields
	// above (the struct without Sig).
	Sig []byte `json:"sig"`
}

// TeamAssignmentVersion is the current format version.
const TeamAssignmentVersion = 1

// signable returns the exact bytes the account signature covers.
func (t *TeamAssignment) signable() ([]byte, error) {
	t2 := *t
	t2.Sig = nil
	return json.Marshal(t2)
}

// Signable returns the exact bytes the account signature covers.
func (t *TeamAssignment) Signable() ([]byte, error) { return t.signable() }

// Sign records the account's signature over the assignment.
func (a *Account) SignTeamAssignment(t *TeamAssignment) error {
	if t.TeamID == "" {
		return errors.New("identity: team assignment needs a team id")
	}
	if len(t.AccountPub) != ed25519.PublicKeySize {
		return fmt.Errorf("identity: team assignment public key must be %d bytes, got %d", ed25519.PublicKeySize, len(t.AccountPub))
	}
	t.Version = TeamAssignmentVersion
	t.AccountID = a.id
	t.Sig = nil
	b, err := t.signable()
	if err != nil {
		return err
	}
	t.Sig = ed25519.Sign(a.priv, b)
	return nil
}

// Verify checks the assignment's internal consistency: the account ID
// matches the embedded public key, and the signature verifies against that
// key. The caller additionally confirms AccountID is the account whose
// network it is checking (an assignment from a DIFFERENT account must be
// refused even though its own signature is valid).
func (t *TeamAssignment) Verify() error {
	if len(t.AccountPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: account public key is %d bytes", ErrTeamBadSignature, len(t.AccountPub))
	}
	if AccountID(t.AccountPub) != t.AccountID {
		return fmt.Errorf("%w: assignment is for account %s, but its key derives %s",
			ErrTeamBadSignature, t.AccountID, AccountID(t.AccountPub))
	}
	b, err := t.signable()
	if err != nil {
		return err
	}
	if !ed25519.Verify(t.AccountPub, b, t.Sig) {
		return ErrTeamBadSignature
	}
	return nil
}
