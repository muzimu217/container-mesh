package discovery

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// displayNameTestSetup mirrors geoTestSetup: one enrolled member device and
// a live node over its member list.
func displayNameTestSetup(t *testing.T) (*identity.MemberList, *identity.Device, *Node) {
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
	return members, dev, NewNode(members)
}

// TestAnAnnouncedDisplayNameReachesTheMemberView pins the happy path: an
// announce with a display name records it, BuildSnapshot's member view
// carries it, and a later announce WITHOUT a name clears it — a device
// that stops reporting a name must not keep wearing the old one forever.
func TestAnAnnouncedDisplayNameReachesTheMemberView(t *testing.T) {
	members, dev, node := displayNameTestSetup(t)

	now := time.Now().UTC()
	node.Register(MemberAnnounce{
		DeviceID:    dev.ID(),
		Endpoints:   []string{"198.51.100.9:7000"},
		DisplayName: "办公室台式机",
		Timestamp:   now,
	}, now)

	if got := node.DisplayName(dev.ID()); got != "办公室台式机" {
		t.Fatalf("the node holds display name %q, want 办公室台式机", got)
	}
	snap := BuildSnapshot(members, node, now)
	mv, ok := snap.Members[dev.ID()]
	if !ok {
		t.Fatal("the member is not in the snapshot")
	}
	if mv.DisplayName != "办公室台式机" {
		t.Fatalf("the member view carries display name %q, want the announced label", mv.DisplayName)
	}

	// The newest announce wins, and an empty name clears the old one.
	later := now.Add(time.Minute)
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: later,
	}, later)
	if got := node.DisplayName(dev.ID()); got != "" {
		t.Fatalf("an unnamed announce left the old name %q in place", got)
	}
	snap = BuildSnapshot(members, node, later)
	if mv := snap.Members[dev.ID()]; mv.DisplayName != "" {
		t.Fatalf("the cleared member view still carries display name %q", mv.DisplayName)
	}
}

// TestAMemberWithoutDisplayNameShowsNothing pins the backward-compatible
// shape: a member that never reported a name produces a member view with NO
// display_name key at all — byte-identical JSON to what the pre-name
// protocol sent.
func TestAMemberWithoutDisplayNameShowsNothing(t *testing.T) {
	members, dev, node := displayNameTestSetup(t)

	now := time.Now().UTC()
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"198.51.100.9:7000"},
		Timestamp: now,
	}, now)

	if got := node.DisplayName(dev.ID()); got != "" {
		t.Fatalf("a member that never announced a name reports %q", got)
	}
	snap := BuildSnapshot(members, node, now)
	mv := snap.Members[dev.ID()]
	b, err := json.Marshal(mv)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "display_name") {
		t.Fatalf("the member view of an unnamed member carries display_name: %s", b)
	}
}

// TestDisplayNameKeyOmitsWhenEmpty pins that an announce WITHOUT a name
// carries no display_name JSON key: the signature is computed over a
// re-marshal, so an old anchor verifying a name-less announce must get the
// exact bytes it always did (C-4: no version bump, no broken signature).
func TestDisplayNameKeyOmitsWhenEmpty(t *testing.T) {
	a := MemberAnnounce{
		DeviceID:  identity.DeviceID("0123456789abcdef"),
		Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	b, _ := json.Marshal(a)
	if strings.Contains(string(b), "display_name") {
		t.Fatalf("an announce without a name carries the display_name key: %s", b)
	}
}

// TestDisplayNameSignatureCoversTheName pins that the display name is
// inside the signed range: editing a captured announce's name breaks the
// signature. The check runs through the node's real Validate path, which is
// what the wire actually enforces.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/discovery/member.go,
// drop DisplayName from signable() — remove the field from the anonymous
// signing struct and a.DisplayName from the conversion literal — so the
// name travels OUTSIDE the signed range. The tampered announce below then
// validates ("a forged name passed the announce signature") and this guard
// goes red. TestAnAnnouncedDisplayNameReachesTheMemberView and
// TestAMemberWithoutDisplayNameShowsNothing stay green under that mutation:
// this is the only guard that pins the signature coverage.
func TestDisplayNameSignatureCoversTheName(t *testing.T) {
	dev, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := MemberAnnounce{
		DeviceID:    dev.ID(),
		Timestamp:   now,
		DisplayName: "办公室台式机",
	}
	sig := a.Sign(dev)
	if err := a.Validate(dev.PublicKey(), sig, now); err != nil {
		t.Fatalf("a valid signed announce with a display name was rejected: %v", err)
	}
	// Tamper with the name: the node must refuse it.
	a2 := a
	a2.DisplayName = "财务部的打印机"
	if err := a2.Validate(dev.PublicKey(), sig, now); err == nil {
		t.Fatal("a forged name passed the announce signature")
	}
}
