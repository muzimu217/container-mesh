// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package discovery

import (
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// TestSnapshotAppliesTheMemberTimeoutAtTheReadPath: Snapshot's presence is
// LIVENESS, not history. A member whose last heartbeat is older than
// MemberTimeout must be absent from the slice even while its entry still
// sits in the node's maps (the sweep that would have deleted it may not
// have run yet — or at all: the studio anchor carried a dead member as
// "online" on the panel for over an hour because every reader trusted
// presence in this slice).
//
// Every consumer — the panel's online map, the probe API's endpoint lookup
// — gets the same rule from this one place: presence here means "alive
// within MemberTimeout", the same bound BuildSnapshot applies.
func TestSnapshotAppliesTheMemberTimeoutAtTheReadPath(t *testing.T) {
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
	node := NewNode(members)

	current := time.Now().UTC()
	node.SetClock(func() time.Time { return current })

	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"10.0.0.7:4500"},
		Timestamp: current,
	}, current)

	if got := len(node.Snapshot()); got != 1 {
		t.Fatalf("a fresh heartbeat must appear in the snapshot, got %d entries", got)
	}

	// One second before the timeout the member is still online.
	current = current.Add(MemberTimeout - time.Second)
	if got := len(node.Snapshot()); got != 1 {
		t.Fatalf("a heartbeat %s old is still within the %s timeout and must appear, got %d entries", MemberTimeout-time.Second, MemberTimeout, got)
	}

	// Past the bound the member is offline — even though nothing deleted
	// its entry (no Sweep ran; the maps still hold it).
	current = current.Add(2 * time.Second)
	if got := len(node.Snapshot()); got != 0 {
		t.Fatalf("a heartbeat past MemberTimeout must NOT appear in the snapshot, got %d entries: %+v", got, node.Snapshot())
	}

	// Membership is untouched: the roster still holds the device, and a
	// fresh heartbeat brings it straight back without re-approval.
	if _, ok := members.Get(dev.ID()); !ok {
		t.Fatal("the read-path bound must never touch membership")
	}
	current = current.Add(30 * time.Second)
	node.Register(MemberAnnounce{
		DeviceID:  dev.ID(),
		Endpoints: []string{"10.0.0.7:4500"},
		Timestamp: current,
	}, current)
	if got := len(node.Snapshot()); got != 1 {
		t.Fatalf("a renewed heartbeat must reappear in the snapshot, got %d entries", got)
	}
}
