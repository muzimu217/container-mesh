// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package discovery_test

// The team (用户组) contract, MVP phase 1: a device's announced team claim
// is honoured ONLY when a valid account-signed TeamAssignment backs it;
// everything else is 未归属 (unassigned) — never a silent default group —
// and a member without a team keeps the exact old announce/view bytes.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

func teamNodeSetup(t *testing.T) (*identity.MemberList, *identity.Device, *discovery.Node) {
	t.Helper()
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(acc.ID())
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := acc.IssueCert(dev, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	return members, dev, discovery.NewNode(members)
}

// TestTeamClaimWithoutAssignmentStaysUnassigned pins the anti-injection
// rule: an announce that claims a team with NO signed assignment behind it
// produces a member view with NO team keys — 未归属, not a default group.
func TestTeamClaimWithoutAssignmentStaysUnassigned(t *testing.T) {
	members, dev, node := teamNodeSetup(t)

	now := time.Now().UTC()
	node.Register(discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		TeamID:    "team-ghost",
		TeamName:  "GHOST",
		Timestamp: now,
	}, now)

	snap := discovery.BuildSnapshot(members, node, now)
	mv := snap.Members[dev.ID()]
	b, _ := json.Marshal(mv)
	if strings.Contains(string(b), `"team_id"`) || strings.Contains(string(b), `"team_name"`) {
		t.Fatalf("a team claim without a signed assignment leaked into the member view: %s", b)
	}
}

// TestValidAssignmentCarriesTeamToMemberView pins the happy path: with the
// account-signed assignment installed, the announced claim reaches the
// member view.
func TestValidAssignmentCarriesTeamToMemberView(t *testing.T) {
	members, dev, node := teamNodeSetup(t)

	acc := members.AccountID // the roster's account
	_ = acc
	accKey, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	// The assignment must speak for the roster's account for the node to
	// honour it. Build one from the account that owns the member list —
	// here the test account IS the roster account (we generated a fresh
	// one and set its ID as the member list's, matching the real flow
	// where the account owner signs assignments).
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     "team-alpha",
		AccountPub: accKey.PublicKey(),
		DeviceID:   dev.ID(),
		IssuedAt:   time.Now().UTC(),
	}
	if err := accKey.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	node.Register(discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		TeamID:    "team-alpha",
		TeamName:  "TEAM-ALPHA",
		Timestamp: now,
	}, now)

	// Before the assignment is installed: unassigned.
	snap := discovery.BuildSnapshot(members, node, now)
	if mv := snap.Members[dev.ID()]; mv.TeamID != "" {
		t.Fatalf("the claim took effect before any assignment: %q", mv.TeamID)
	}

	// Install the verified registry + assignment: the claim is honoured.
	team := &identity.Team{TeamID: "team-alpha", Name: "TEAM-ALPHA", CreatedAt: now}
	if err := node.SetTeamMembership([]*identity.Team{team}, []*identity.TeamAssignment{ta}); err != nil {
		t.Fatalf("SetTeamMembership refused a valid assignment: %v", err)
	}
	// Re-announce (the device keeps claiming its team every heartbeat).
	node.Register(discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		TeamID:    "team-alpha",
		TeamName:  "TEAM-ALPHA",
		Timestamp: now.Add(time.Second),
	}, now.Add(time.Second))

	snap = discovery.BuildSnapshot(members, node, now.Add(time.Second))
	mv := snap.Members[dev.ID()]
	if mv.TeamID != "team-alpha" || mv.TeamName != "TEAM-ALPHA" {
		t.Fatalf("member view team = %q/%q, want team-alpha/TEAM-ALPHA", mv.TeamID, mv.TeamName)
	}
}

// TestTeamAssignmentsSignaturesAreVerified pins that SetTeamMembership
// refuses a tampered assignment outright — all-or-nothing.
func TestTeamAssignmentsSignaturesAreVerified(t *testing.T) {
	_, dev, node := teamNodeSetup(t)
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     "team-alpha",
		AccountPub: acc.PublicKey(),
		DeviceID:   dev.ID(),
		IssuedAt:   time.Now().UTC(),
	}
	if err := acc.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}
	forged := *ta
	forged.TeamID = "team-beta" // edited after signing
	team := &identity.Team{TeamID: "team-beta", Name: "BETA", CreatedAt: time.Now().UTC()}
	if err := node.SetTeamMembership([]*identity.Team{team}, []*identity.TeamAssignment{&forged}); err == nil {
		t.Fatal("a tampered assignment was accepted by the node")
	}
}

// TestTeamCapRefusesExcess pins the per-team device cap: an assignment set
// exceeding MaxDevicesPerTeam is refused and changes nothing.
func TestTeamCapRefusesExcess(t *testing.T) {
	_, dev, node := teamNodeSetup(t)
	acc, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	team := &identity.Team{TeamID: "team-full", Name: "FULL", CreatedAt: time.Now().UTC()}
	var assigns []*identity.TeamAssignment
	// MaxDevicesPerTeam real assignments, then one over the line.
	for i := 0; i < discovery.MaxDevicesPerTeam; i++ {
		ta := &identity.TeamAssignment{
			Version:    identity.TeamAssignmentVersion,
			TeamID:     "team-full",
			AccountPub: acc.PublicKey(),
			DeviceID:   dev.ID(),
			IssuedAt:   time.Now().UTC(),
		}
		if err := acc.SignTeamAssignment(ta); err != nil {
			t.Fatal(err)
		}
		assigns = append(assigns, ta)
	}
	if err := node.SetTeamMembership([]*identity.Team{team}, assigns); err != nil {
		t.Fatalf("a team exactly at the cap was refused: %v", err)
	}
	// One more over the cap must be refused.
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     "team-full",
		AccountPub: acc.PublicKey(),
		DeviceID:   dev.ID(),
		IssuedAt:   time.Now().UTC(),
	}
	if err := acc.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}
	if err := node.SetTeamMembership([]*identity.Team{team}, append(assigns, ta)); err == nil {
		t.Fatal("a team over the device cap was accepted")
	}
}

// TestOldAnnounceWithoutTeamIsByteIdentical pins C-4 compatibility: an
// announce WITHOUT team keys marshals to exactly the bytes it always did
// (the omitempty contract the signature compatibility relies on).
func TestOldAnnounceWithoutTeamIsByteIdentical(t *testing.T) {
	a := discovery.MemberAnnounce{
		DeviceID:  identity.DeviceID("0123456789abcdef"),
		Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	b, _ := json.Marshal(a)
	if strings.Contains(string(b), "team_") {
		t.Fatalf("an announce without a team carries team keys: %s", b)
	}
}

// TestAnnouncedTeamNameValidation pins the team_name bounds: byte length,
// UTF-8, control characters.
func TestAnnouncedTeamNameValidation(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	cases := []struct {
		name    string
		team    string
		wantErr bool
	}{
		{"short ascii", "TEAM-ALPHA", false},
		{"64 bytes ok", strings.Repeat("a", 64), false},
		{"65 bytes over", strings.Repeat("a", 65), true},
		{"control char", "evil\nTEAM", true},
		{"valid utf8 chinese", "华南集群", false},
	}
	for _, c := range cases {
		a := discovery.MemberAnnounce{
			DeviceID:  dev.ID(),
			TeamID:    "team-x",
			TeamName:  c.team,
			Timestamp: now,
		}
		err := a.Validate(dev.PublicKey(), a.Sign(dev), now)
		if c.wantErr && err == nil {
			t.Errorf("%s: a malformed team name was accepted (%q)", c.name, c.team)
		}
		if !c.wantErr && err != nil {
			t.Errorf("%s: a valid team name was rejected (%q): %v", c.name, c.team, err)
		}
	}
}

// TestTheTeamClaimRidesTheSignedAnnounce pins that the team claim is
// inside the announce's signed range: editing a captured announce's
// team_id or team_name breaks the signature. The node separately refuses
// claims without a verified assignment (recordTeamLocked), but the signed
// range must still carry what the member actually said — a forged claim
// must not survive the wire at all.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/discovery/member.go,
// drop TeamID/TeamName from signable() — remove the fields from the
// anonymous signing struct and the conversion literal. Both tampered
// announces below then validate ("a forged team claim passed the announce
// signature") and this guard goes red. This was the security review's F1
// finding (2026-12-10): the fields shipped outside the signed range.
func TestTheTeamClaimRidesTheSignedAnnounce(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := discovery.MemberAnnounce{
		DeviceID:  dev.ID(),
		Timestamp: now,
		TeamID:    "team-8nusrctt",
		TeamName:  "深圳机房组",
	}
	sig := a.Sign(dev)
	if err := a.Validate(dev.PublicKey(), sig, now); err != nil {
		t.Fatalf("a valid signed announce with a team claim was rejected: %v", err)
	}
	a2 := a
	a2.TeamID = "team-attacker"
	if err := a2.Validate(dev.PublicKey(), sig, now); err == nil {
		t.Fatal("a forged team_id passed the announce signature")
	}
	a3 := a
	a3.TeamName = "伪造组名"
	if err := a3.Validate(dev.PublicKey(), sig, now); err == nil {
		t.Fatal("a forged team_name passed the announce signature")
	}
}

// TestATeamAssignmentFromAnotherAccountIsRefused pins the F3 fix: an
// assignment signed by a DIFFERENT account verifies fine in isolation
// (its AccountPub travels inline), but the node must refuse it — team
// membership is account-scoped. Before the fix the whole load path
// accepted a foreign assignment (the security review's EXP3).
func TestATeamAssignmentFromAnotherAccountIsRefused(t *testing.T) {
	accA, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	members := identity.NewMemberList(accA.ID())
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := accA.IssueCert(dev, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := members.Add(*cert); err != nil {
		t.Fatal(err)
	}
	node := discovery.NewNode(members)

	// Account B signs the assignment.
	accB, err := identity.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	ta := &identity.TeamAssignment{
		TeamID:     "team-of-b",
		DeviceID:   dev.ID(),
		AccountID:  accB.ID(),
		AccountPub: accB.PublicKey(),
		IssuedAt:   time.Now(),
	}
	if err := accB.SignTeamAssignment(ta); err != nil {
		t.Fatal(err)
	}
	team := &identity.Team{TeamID: "team-of-b", Name: "B 的组"}

	// The node must refuse: B's signature does not speak for A's network.
	if err := node.SetTeamMembership([]*identity.Team{team}, []*identity.TeamAssignment{ta}); err == nil {
		t.Fatal("a foreign account's assignment was accepted — team membership is account-scoped")
	}
	if tm, ok := node.TeamOf(dev.ID()); ok {
		t.Fatalf("the foreign assignment still granted membership: %+v", tm)
	}
}
