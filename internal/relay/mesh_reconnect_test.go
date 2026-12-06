// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
)

// TestMeshMembersReconnectDoesNotHotPush pins the F-1 fix, with the bound
// it now takes.
//
// A member that reconnects holds two members streams for a moment. Before
// the F-1 fix, Subscribe closed the old subscription channel, and a closed
// channel is always ready to receive: the old stream's select took its
// receive branch immediately and forever and pushed a full snapshot as fast
// as it could write one. Measured on a real anchor: 15.8 MB in 15 s, with no
// upper bound.
//
// The orphaning itself turned out to be a defect (see
// TestAOneShotStreamUnderAMemberDoesNotTakeItOffline), so a second stream no
// longer closes the first. The bound is the same as before, read on the older
// stream: one change, one push, then silence.
func TestMeshMembersReconnectDoesNotHotPush(t *testing.T) {
	f := newMeshFixture(t, 2)
	_, ts, _ := newMeshRelay(t, f.members)

	// The first stream for devices[0].
	first := dialMembers(t, ts, f.devices[0], membersAuthHeaders(f.devices[0]))
	if snap := recvSnapshot(t, first); len(snap.Members) != 2 {
		t.Fatalf("initial snapshot: %d members", len(snap.Members))
	}

	// The member reconnects: a second stream for the SAME device.
	second := dialMembers(t, ts, f.devices[0], membersAuthHeaders(f.devices[0]))
	if snap := recvSnapshot(t, second); len(snap.Members) != 2 {
		t.Fatalf("reconnect snapshot: %d members", len(snap.Members))
	}

	// One change of the member view. The newer stream gets the push.
	resp, body := postRegister(t, ts, signedAnnounce(f.devices[1], []string{"8.8.8.9:7000"}, time.Now()))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("announce: HTTP %d (body %s)", resp.StatusCode, body)
	}
	snap := recvSnapshot(t, second)
	if mv, ok := snap.Members[f.devices[1].ID()]; !ok || !mv.Online {
		t.Fatalf("live stream did not get the push: %+v", mv)
	}

	// The older stream is a live connection too: it gets the same push.
	if snap := recvSnapshot(t, first); !snap.Members[f.devices[1].ID()].Online {
		t.Fatalf("the older stream did not get the push: %+v", snap.Members[f.devices[1].ID()])
	}
	// And then nothing until the next change. A hot loop would deliver a
	// snapshot as fast as the socket could write one.
	_ = first.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if msg, err := first.Recv(); err == nil {
		t.Fatalf("the older stream is pushed without a change (%d bytes): that is the storm", len(msg))
	}
}

// TestAOneShotStreamUnderAMemberDoesNotTakeItOffline pins the presence flap.
//
// A member's join process holds one members stream. A one-shot command run
// under the same identity (status, mesh ping, msg) opens a second one and
// closes it when it ends. That must cost the member nothing.
//
// It used to cost the member its presence. A second stream under a device
// closed the first stream's subscription; the join process's stream was the
// one orphaned, and its handler returned; and when the one-shot's own stream
// closed, the device had no stream left. The node expired it on the fast
// path and pushed "offline" to everybody, until the join process reconnected
// and announced again. Measured on one machine, loopback: ten one-shot
// commands under a member's identity, ten offline spells in another member's
// view, with the member's listener up the whole time.
func TestAOneShotStreamUnderAMemberDoesNotTakeItOffline(t *testing.T) {
	f := newMeshFixture(t, 3)
	_, ts, _ := newMeshRelay(t, f.members)
	member := f.devices[1]
	watcher := f.devices[2]

	// The join process: announce, then the long-lived stream.
	if resp, body := postRegister(t, ts, signedAnnounce(member, []string{"8.8.8.9:7000"}, time.Now())); resp.StatusCode != http.StatusOK {
		t.Fatalf("the member's announce: HTTP %d (body %s)", resp.StatusCode, body)
	}
	live := dialMembers(t, ts, member, membersAuthHeaders(member))
	if snap := recvSnapshot(t, live); !snap.Members[member.ID()].Online {
		t.Fatal("the member should be online in its own first snapshot")
	}

	// Another member watches.
	obs := dialMembers(t, ts, watcher, membersAuthHeaders(watcher))
	if snap := recvSnapshot(t, obs); !snap.Members[member.ID()].Online {
		t.Fatal("the watcher should see the member online")
	}

	// Ten one-shot commands under the member's identity: a stream that
	// opens, reads its first snapshot, and closes.
	for i := 0; i < 10; i++ {
		oneShot := dialMembers(t, ts, member, membersAuthHeaders(member))
		_ = recvSnapshot(t, oneShot)
		_ = oneShot.Close()
	}

	// The watcher must not have been told that the member went offline. A
	// push that keeps it online is fine (the command's own announce may
	// carry a change); silence is fine too.
	_ = obs.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	if msg, err := obs.Recv(); err == nil {
		var snap discovery.MemberSnapshot
		if err := json.Unmarshal(msg, &snap); err != nil {
			t.Fatalf("the watcher's push does not decode: %v", err)
		}
		if mv, ok := snap.Members[member.ID()]; !ok || !mv.Online {
			t.Fatalf("a one-shot command under a member's identity took the member offline in another member's view: %+v", mv)
		}
	}

	// And the join process's stream is still served: the next change reaches it.
	if resp, body := postRegister(t, ts, signedAnnounce(member, []string{"8.8.8.10:7000"}, time.Now())); resp.StatusCode != http.StatusOK {
		t.Fatalf("the member's second announce: HTTP %d (body %s)", resp.StatusCode, body)
	}
	snap := recvSnapshot(t, live)
	if eps := snap.Members[member.ID()].Endpoints; len(eps) != 1 || eps[0] != "8.8.8.10:7000" {
		t.Fatalf("the join process's stream no longer receives changes (endpoints %v): it was orphaned by the one-shot streams", eps)
	}
}
