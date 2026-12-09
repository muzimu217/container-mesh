// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package discovery

import (
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// RegisterRequest is the POST /mesh/register body. Both sides (relay handler
// and discovery client) share this type so the wire shape has exactly one
// definition; a field renamed in one place cannot silently desynchronize the
// other.
type RegisterRequest struct {
	Announce MemberAnnounce `json:"announce"`
	Sig      []byte         `json:"sig"`
}

// MeshAuthContext prefixes the bytes a member signs to prove membership on
// the /mesh/members stream. It binds the signature to this specific purpose,
// so a signature produced for an announce can never be replayed as a stream
// credential or vice versa.
const MeshAuthContext = "cmesh-members-auth"

// MembersAuthHeaders carries the credentials a client presents on
// /mesh/members. The signature covers MeshAuthContext + device ID + the
// RFC3339Nano timestamp in X-Mesh-Time; the receiver enforces the same
// ±AnnounceClockSkew window as announces, so a captured header set dies with
// its timestamp.
const (
	HeaderMeshDevice = "X-Mesh-Device"
	HeaderMeshTime   = "X-Mesh-Time"
	HeaderMeshSig    = "X-Mesh-Sig"
)

// MemberView is one member as the snapshot wire format carries it: the cert
// (which the client re-verifies against the account key it got in the
// invite), the node's record of reachability, and a derived online flag.
//
// Online is derived at snapshot build time, not stored: liveness is the
// node's opinion about a moving target, and every push re-derives it.
type MemberView struct {
	Cert      identity.DeviceCert `json:"cert"`
	Endpoints []string            `json:"endpoints,omitempty"`
	// RelayEndpoints are the addresses on which this member accepts
	// RELAYS, as opposed to direct connections.
	//
	// They are a separate field because a relay session speaks its own
	// ALPN, and a requester that wants to reach a target through a trunk
	// has to reach the RIGHT endpoint list: with a separate relay port
	// the direct endpoints would fail the ALPN negotiation.
	//
	// The separation is by PROTOCOL, not by PORT: in the default shape
	// the relay rides on the same socket as the direct link (ALPN is
	// negotiated per connection), and the two lists hold the same
	// addresses. The field stays because an operator can still put the
	// relay on a port of its own (--relay-port), and then the two lists
	// differ.
	//
	// Empty for every member that does not run a trunk, which is every
	// client today.
	RelayEndpoints []string `json:"relay_endpoints,omitempty"`
	// GeoRegion/GeoCity/GeoLat/GeoLng are the member's OPTIONAL
	// self-reported location. Empty strings / 0,0 mean "not reported": the
	// key is omitted entirely so a view for an old member looks exactly as
	// it did before the fields existed.
	GeoRegion string  `json:"geo_region,omitempty"`
	GeoCity   string  `json:"geo_city,omitempty"`
	GeoLat    float64 `json:"geo_lat,omitempty"`
	GeoLng    float64 `json:"geo_lng,omitempty"`
	// DisplayName is the member's OPTIONAL self-reported label, carried
	// from its signed announce under the same rules as the geo fields:
	// the key is omitted entirely when the member never reported one, so
	// a view for an old member looks exactly as it did before the field
	// existed.
	DisplayName string `json:"display_name,omitempty"`
	// Env is the member's OPTIONAL self-reported runtime environment,
	// carried from its signed announce under the same omission rule:
	// nil (no key) when the member never reported one — the panel hides
	// the whole environment block for such a member.
	Env *MemberEnv `json:"env,omitempty"`
	// RttMicros is the member's measured anchor round-trip (its own
	// signed report, one beat stale); omitted until the first heartbeat
	// completes. The panel renders it only while the member is online.
	RttMicros int64 `json:"rtt_micros,omitempty"`
	// TeamID/TeamName are the device's VERIFIED team membership (用户组),
	// backed by the account's signed TeamAssignment the node holds. Empty
	// means 未归属 (unassigned): an old device, a device without an
	// assignment, or a device whose announced team claim has no matching
	// assignment — never a silent default group. The keys are omitted so a
	// view for an unassigned member looks byte-identical to what the
	// pre-team protocol sent.
	TeamID    string    `json:"team_id,omitempty"`
	TeamName  string    `json:"team_name,omitempty"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
	Online    bool      `json:"online"`
}

// MemberSnapshot is what GET /mesh/members pushes: who belongs (from the
// member list), who is reachable right now (from the node's liveness view).
//
// A snapshot is a whole view, not a delta: member counts are tens, a delta
// protocol would need its own ordering rules, and a client that missed a
// push just waits for the next full one. The version travels so a client can
// ignore stale out-of-order copies.
//
// Delegations travel with it for one reason: a member that joined under a
// team credential holds a certificate signed by a DELEGATOR, and the
// client's trust model only knows the account key. Without the delegation
// record that proves the delegator was authorised, such a member would
// verify as a forgery and be dropped from every view — the device would be
// in the network and invisible to it (M4-CREDENTIAL.md).
type MemberSnapshot struct {
	AccountID   identity.DeviceID                `json:"account_id"`
	Version     uint64                           `json:"version"`
	Members     map[identity.DeviceID]MemberView `json:"members"`
	Delegations []identity.Delegation            `json:"delegations,omitempty"`
}

// liveDelegations lists the delegations that are still usable.
//
// The expired ones are left out, exactly as the expired CERTIFICATES are.
// A lapsed delegation authorises nothing: every client that receives it
// rejects it and logs a warning — and since the roster keeps the record
// (nothing reaps it), EVERY client logged that warning on EVERY snapshot,
// for every lapsed credential, forever.
//
// The external tester saw it plainly: a forty-member network carried four
// stale delegations, and every snapshot produced four warnings that said
// nothing an operator could act on.
//
// The roster still keeps the record — this only decides what TRAVELS.
func liveDelegations(members *identity.MemberList, now time.Time) []identity.Delegation {
	all := members.DelegationList()
	out := make([]identity.Delegation, 0, len(all))
	for _, d := range all {
		if d.ExpiresAt.IsZero() {
			// No expiry recorded: it never lapses.
			out = append(out, d)
			continue
		}
		if now.After(d.ExpiresAt) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// BuildSnapshot combines the member list (who belongs) with the node's
// liveness view (who announced recently). Members with no recorded heartbeat
// appear with Online=false and no endpoints: they are part of the network —
// they may receive approval-based services — but are not dialable now.
func BuildSnapshot(members *identity.MemberList, n *Node, now time.Time) *MemberSnapshot {
	snap := &MemberSnapshot{
		AccountID:   members.AccountID,
		Version:     members.CurrentVersion(),
		Members:     make(map[identity.DeviceID]MemberView, members.Count()),
		Delegations: liveDelegations(members, now),
	}
	for _, id := range members.IDs() {
		mm, ok := members.Get(id)
		if !ok {
			continue // list mutated mid-iteration; next push will be correct
		}
		// Expired certificates are not sent at all: the client would drop
		// them anyway (a lapsed cert no longer proves membership), and
		// sending them first only widens the window where an old cert is
		// treated as a live member (security review F3).
		if mm.Cert.Expired(now) {
			continue
		}
		view := MemberView{Cert: mm.Cert}
		// Endpoints are announcement state and are shown regardless of
		// liveness: a members-stream gap does not mean the member's UDP
		// listener is gone, and a dial attempt against the last advertised
		// address beats a blind "no endpoints" hint (issue #8 — endpoint
		// oscillation fix). Online remains the pure liveness signal (P-5).
		if eps := n.Endpoints(id); len(eps) > 0 {
			view.Endpoints = eps
		}
		if eps := n.RelayEndpoints(id); len(eps) > 0 {
			view.RelayEndpoints = eps
		}
		// The location claim travels only when the member reported one: a
		// member without geo keeps the exact view shape it always had.
		if g, ok := n.Geo(id); ok {
			view.GeoRegion, view.GeoCity, view.GeoLat, view.GeoLng = g.Region, g.City, g.Lat, g.Lng
		}
		// The same omission rule for the name: an unnamed member keeps
		// the exact view shape it always had, and every reader falls back
		// to the device ID on its own.
		view.DisplayName = n.DisplayName(id)
		// The same omission rule for the environment: nil keeps the key
		// out of the view entirely.
		view.Env = n.Env(id)
		view.RttMicros = n.Rtt(id)
		// The team travels only when a verified assignment backs it: a
		// member without one keeps the exact view shape it always had.
		if tm, ok := n.TeamOf(id); ok {
			view.TeamID, view.TeamName = tm.TeamID, tm.TeamName
		}
		if t, seen := n.LastSeen(id); seen && now.Sub(t) <= MemberTimeout {
			view.Online = true
			view.LastSeen = t
		}
		snap.Members[id] = view
	}
	return snap
}
