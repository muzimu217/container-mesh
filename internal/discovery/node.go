// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package discovery

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// Node is the in-memory discovery service. Any member can host one.
//
// It is deliberately not an HTTP server here: the relay package mounts this
// behind /mesh/* and reuses its own rate limiting and TLS. Keeping the state
// machine separate from the transport means the tests exercise membership
// semantics without any socket.
type Node struct {
	mu      sync.Mutex
	members *identity.MemberList
	// lastSeen and endpoints mirror the member list; they live in a parallel
	// map because MemberList is the identity package's verified view (who
	// belongs), while freshness and addresses are the discovery layer's view
	// (who is reachable right now).
	lastSeen map[identity.DeviceID]time.Time
	endpts   map[identity.DeviceID][]string
	// relayEndpts are the addresses on which a member ACCEPTS RELAYS.
	//
	// They are separate from the direct-link endpoints because a relay
	// session uses its own ALPN, and one UDP socket can serve only one
	// ALPN — so the relay listener is a different port. A requester that
	// wants to reach a target through a trunk has to dial the TRUNK's
	// relay endpoint, not its direct one; without this field the two are
	// indistinguishable and the relay path cannot be dialled at all.
	//
	// Only a node that runs a trunk has these.
	relayEndpts map[identity.DeviceID][]string

	// geoInfo is a member's OPTIONAL self-reported location (region, city,
	// lat/lng). It is announcement state like the endpoints: the node does
	// not verify a location claim, it records what the member's signed
	// announce said. Empty / zero means "not reported" and shows as
	// 未登记 downstream.
	geoInfo map[identity.DeviceID]GeoInfo

	// displayNames is a member's OPTIONAL self-reported label. Same
	// announcement-state rules as geoInfo: the newest signed announce
	// wins, an empty name clears the old one (a device that stops
	// reporting a name must not keep wearing the previous one forever),
	// and the node never invents a name — a member without one falls back
	// to its device ID in every view.
	displayNames map[identity.DeviceID]string

	// envReports is a member's OPTIONAL self-reported runtime
	// environment, under the same announcement-state rules: the newest
	// signed announce wins, nil clears the old one, and the node never
	// invents a report. Nil means the member never reported (or stopped
	// reporting) — the panel hides the whole block for such a member
	// instead of rendering empty rows.
	envReports map[identity.DeviceID]*MemberEnv

	// rtts is a member's MEASURED round-trip to its anchor (microseconds,
	// from the signed announce). Same newest-wins rules as everything
	// else announcement-shaped; the panel renders it only for ONLINE
	// members so a stale number never masquerades as a live one.
	rtts map[identity.DeviceID]int64

	// teamAssignments holds the VERIFIED team assignments the account
	// signed, keyed by device. This is the auditable source of team
	// membership: an announce's team_id only takes effect when a valid,
	// account-signed assignment for that device names the same team.
	// Anything else is 未归属 (unassigned) — never a silent default group.
	teamAssignments map[identity.DeviceID]*identity.TeamAssignment

	// teamRegistry is the account's registered teams (TeamID -> Team),
	// supplied by the account owner via the CLI. Names here are what the
	// panel shows; the assignments reference TeamIDs.
	teamRegistry map[string]*identity.Team

	// lastSeenAt remembers WHEN a device was last present, and it survives
	// the device going offline. It is deliberately NOT the same map as
	// lastSeen: presence (is it reachable right now) and freshness (when
	// was it last around) are different facts, and merging them would make
	// an offline device look online. The panel needs the second fact — a
	// member that dropped out must still say when it was last there.
	lastSeenAt map[identity.DeviceID]time.Time

	// sessionTS remembers which presence session each device is in: the
	// timestamp of the newest announce it sent (the member's own clock).
	// An explicit LEAVE (P-5b) names the session it ends, so a departure
	// that belongs to an OLDER session cannot end the current one — the
	// member reconnected after that session began, and the late message
	// must not take its new connection offline (the reconnect race).
	sessionTS map[identity.DeviceID]time.Time

	// subs are the connected members receiving pushes. A device can hold
	// more than one members stream at a time — its long-running join
	// process and a one-shot command run under the same identity — so every
	// stream has a channel of its own.
	subs map[identity.DeviceID]map[chan struct{}]struct{}

	// streams counts live members-stream connections per device. It is the
	// fast liveness path (R-2.2's "transport-level break detection"): when a
	// member's process dies — kill -9, cable pull, destroyed netns — the
	// kernel closes its socket and the node sees the stream end within
	// seconds, an order of magnitude ahead of the heartbeat timeout, which
	// remains only as the fallback for "connection alive, process hung".
	streams map[identity.DeviceID]int

	// now is injectable for tests.
	now func() time.Time
}

// NewNode builds a discovery node over an existing member list. The list is
// the source of truth for membership; the node only adds liveness and
// addresses on top.
func NewNode(members *identity.MemberList) *Node {
	return &Node{
		members:         members,
		lastSeen:        make(map[identity.DeviceID]time.Time),
		lastSeenAt:      make(map[identity.DeviceID]time.Time),
		sessionTS:       make(map[identity.DeviceID]time.Time),
		endpts:          make(map[identity.DeviceID][]string),
		relayEndpts:     make(map[identity.DeviceID][]string),
		geoInfo:         make(map[identity.DeviceID]GeoInfo),
		displayNames:    make(map[identity.DeviceID]string),
		envReports:      make(map[identity.DeviceID]*MemberEnv),
		rtts:            make(map[identity.DeviceID]int64),
		teamAssignments: make(map[identity.DeviceID]*identity.TeamAssignment),
		teamRegistry:    make(map[string]*identity.Team),
		subs:            make(map[identity.DeviceID]map[chan struct{}]struct{}),
		streams:         make(map[identity.DeviceID]int),
		now:             time.Now,
	}
}

// AttachStream records that id has an open members-stream connection.
func (n *Node) AttachStream(id identity.DeviceID) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.streams[id]++
}

// DetachStream removes one members-stream connection for id. When it was the
// last one, the device's reachability expires IMMEDIATELY and subscribers
// are pushed the change — this is the fast-offline path that makes P-5's
// ≤10 s bound achievable for kill -9 style deaths (the heartbeat timeout
// only has to catch the hung-process case it was designed for).
//
// Reachability expires, but the ANNOUNCED ENDPOINTS PERSIST: they are what
// the member's listener last advertised and remain valid dial candidates
// while that UDP listener is alive. A stream reconnect gap or an idle
// -timeout cycle must not blank them — deleting endpoints here produced a
// ~30 s online/no-endpoints oscillation on every quiet network (issue #8,
// report 2 §4). Sweep still clears endpoints at the heartbeat-timeout
// horizon if the member stays gone.
//
// Reconnect overlap is safe: a member that re-dials before its old socket's
// death is noticed holds count 2; the old stream's detach leaves 1 and the
// device stays online.
func (n *Node) DetachStream(id identity.DeviceID) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.streams[id] > 1 {
		n.streams[id]--
		return
	}
	delete(n.streams, id)
	if _, wasOnline := n.lastSeen[id]; wasOnline {
		delete(n.lastSeen, id)
		// Remember when the device was last around: it is offline now, but
		// "when did it go" is still worth showing.
		n.lastSeenAt[id] = n.now()
		n.notifyAll()
	}
}

// Register applies an announce AFTER the caller has validated it.
//
// The node re-checks membership itself (the cheap check — one map lookup)
// because an unauthenticated Register is the single worst hole in this layer:
// any caller that forgets Validate turns the node into an injection point
// that pushes attacker-chosen endpoints to every subscriber. The expensive
// checks (signature, timestamp, endpoint shapes) stay in the caller's
// Validate call; membership is duplicated here as a structural backstop.
//
// A LEAVE (a.Leave) is the explicit graceful departure (P-5b): instead of
// refreshing the presence it ENDS it, and subscribers are pushed the change
// so every other member's view shows the departure right away.
//
// The boolean reports whether the endpoints changed, so the HTTP layer can
// decide whether the update is worth pushing. For a LEAVE it reports
// whether the presence actually ended.
func (n *Node) Register(a MemberAnnounce, when time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	// Structural backstop: refuse to record state for a non-member even if
	// the caller skipped Validate (external security review, high finding).
	if !n.members.Contains(a.DeviceID) {
		return false
	}
	if a.Leave {
		return n.leaveLocked(a, when)
	}
	// The relay endpoints a member publishes are recorded separately from
	// its direct ones: they are the addresses on which it accepts RELAYS,
	// and the relay path is dialled there.
	//
	// The map is written DIRECTLY: Register already holds n.mu, and
	// calling SetRelayEndpoints would take it again — a self-deadlock on
	// a non-reentrant mutex. (It hung the whole package under -race,
	// which is how it was found.)
	// The presence session advances with every accepted announce: the
	// newest announce's timestamp defines the session a LEAVE has to name.
	// It only moves forward — a replayed OLD announce must not roll the
	// session reference back (that would make a legitimate departure look
	// stale and cost the node its explicit path).
	if ts, ok := n.sessionTS[a.DeviceID]; !ok || a.Timestamp.After(ts) {
		n.sessionTS[a.DeviceID] = a.Timestamp
	}
	// An announce from a device with no recorded presence is an
	// offline→online TRANSITION (C-4/R39-1): DetachStream pushed the
	// offline side, and if this register only refreshed state, subscribers
	// kept showing the device offline until some unrelated change pushed —
	// measured 147.7 s stale. The presence flip is worth a push even when
	// the endpoints are identical; the boolean stays endpoint-changed so
	// the HTTP layer's "changed" logging keeps its meaning.
	_, wasOnline := n.lastSeen[a.DeviceID]
	// An EMPTY announce is presence-only. Endpoints are announcement state —
	// the last thing the member's real listener advertised — and a
	// zero-length list must not wipe them: a second announcer with no
	// endpoint knowledge (one-shot view clients, issue #8 D-7) would
	// otherwise blank the endpoints a running join process announced, making
	// the machine undialable for up to a heartbeat. A device that genuinely
	// has no endpoints never HAD any, so this is a no-op for the C-3 case.
	// The location claim is recorded BEFORE this return: a member that
	// reports only a location (a box with no inbound path) still deserves
	// its pin on the map.
	n.geoInfo[a.DeviceID] = GeoInfo{Region: a.GeoRegion, City: a.GeoCity, Lat: a.GeoLat, Lng: a.GeoLng}
	// The name claim is recorded BEFORE this return too: a member that
	// reports only a name (no endpoints yet) still deserves its label.
	n.displayNames[a.DeviceID] = a.DisplayName
	// The environment report is recorded before the return as well —
	// same reason: a member that reports only its environment still
	// deserves the panel block.
	n.envReports[a.DeviceID] = a.Env
	// The measured RTT rides here too: a member that reports only its
	// latency still deserves the probe row.
	if a.RttMicros > 0 {
		n.rtts[a.DeviceID] = a.RttMicros
	}
	n.recordTeamLocked(a.DeviceID, a.TeamID, a.TeamName)
	if len(a.Endpoints) == 0 {
		n.lastSeen[a.DeviceID] = when
		n.lastSeenAt[a.DeviceID] = when
		if !wasOnline {
			n.notifyAll()
		}
		return false
	}
	// The change test must cover the RELAY endpoints too.
	//
	// It used to compare only the direct ones, which is wrong in the
	// same-port form (D76): there the trunk shares the direct-link port,
	// so the anchor's DIRECT endpoints never change — but its RELAY
	// endpoints appear for the first time when the trunk is switched on.
	// The comparison said "nothing changed", the view was not pushed, and
	// every requester kept a snapshot with no relay endpoint — so no
	// requester could find the trunk at all.
	//
	// The real-machine acceptance of round 62 found exactly this: the
	// anchor logged "the relay protocol shares the direct-link port", and
	// the member view showed no relay endpoints anywhere.
	changed := !equalStrings(n.endpts[a.DeviceID], a.Endpoints) ||
		!equalStrings(n.relayEndpts[a.DeviceID], a.RelayEndpoints)
	// Copy: the announce's Endpoints slice belongs to the caller (it may be a
	// buffer the transport reuses), so storing the reference would let a later
	// message silently rewrite the recorded state.
	n.endpts[a.DeviceID] = append([]string(nil), a.Endpoints...)
	// The geo info is announcement state too: the newest announce's
	// location claim wins. An empty geo set clears the previous one —
	// a device that stops reporting a location must not keep the old
	// one pinned on the map forever.
	n.geoInfo[a.DeviceID] = GeoInfo{Region: a.GeoRegion, City: a.GeoCity, Lat: a.GeoLat, Lng: a.GeoLng}
	// The name is announcement state as well: the newest announce's name
	// wins. An empty name clears the previous one — a device that stops
	// reporting a name must not keep the old label forever.
	n.displayNames[a.DeviceID] = a.DisplayName
	// The environment report follows the same newest-wins rule: a nil
	// report clears the old one, so a member that stops reporting its
	// environment loses the panel block instead of keeping stale facts.
	n.envReports[a.DeviceID] = a.Env
	// The RTT is announcement state too; zero keeps the last value (a
	// beat without a number is not a new measurement), but a NEW number
	// always replaces the old.
	if a.RttMicros > 0 {
		n.rtts[a.DeviceID] = a.RttMicros
	}
	n.recordTeamLocked(a.DeviceID, a.TeamID, a.TeamName)
	// The relay endpoints are written AFTER the change test above, so the
	// test compares the PREVIOUS relay endpoints against the new ones.
	// Writing first would make the comparison always say "unchanged" —
	// which is exactly what the round-62 real-machine acceptance caught:
	// the anchor announced its relay endpoints, the node recorded them,
	// and no requester was ever told, because the view was not pushed.
	if len(a.RelayEndpoints) > 0 {
		n.relayEndpts[a.DeviceID] = append([]string(nil), a.RelayEndpoints...)
	}
	n.lastSeen[a.DeviceID] = when
	n.lastSeenAt[a.DeviceID] = when
	if changed || !wasOnline {
		n.notifyAll()
	}
	return changed
}

// leaveLocked applies an explicit graceful departure (P-5b). The caller
// holds n.mu.
//
// The departure ends the member's PRESENCE, not its membership: a member
// that left is still a member and may come back (the member list is the
// identity layer's business, this is the reachability view).
//
// Three rules make the departure safe to broadcast repeatedly and to
// deliver late:
//
//   - It only ends the CURRENT presence session. A departure that names an
//     older session belongs to a connection that is already gone: the
//     member reconnected after that session began, and taking the new
//     connection offline would be a false "offline" for a live member (the
//     reconnect race).
//   - It is idempotent: a member that is already offline stays offline,
//     and no subscriber is woken for a change that did not happen.
//   - The announced endpoints SURVIVE, exactly like a stream detach: they
//     are what the member's listener last advertised, and blanking them
//     would make an offline member undialable for a whole heartbeat (issue
//     #8 endpoint-oscillation fix).
func (n *Node) leaveLocked(a MemberAnnounce, when time.Time) bool {
	if a.Session != 0 {
		if ts, ok := n.sessionTS[a.DeviceID]; ok && a.Session < ts.UnixNano() {
			// A departure from an older presence session: the member is in a
			// newer one, and that one is alive. Ignore the late message.
			return false
		}
	}
	if _, online := n.lastSeen[a.DeviceID]; !online {
		// Already gone (a repeated departure, or a member that was never
		// here): nothing changes, nothing to push.
		return false
	}
	delete(n.lastSeen, a.DeviceID)
	// "When did it go" stays available for the operator's view.
	n.lastSeenAt[a.DeviceID] = when
	n.notifyAll()
	return true
}

// LastSeenAt reports when the device was last present — online now or not.
// Unlike LastSeen (which answers "is it reachable right now"), this survives
// the device going offline, so an operator can see when a member dropped.
func (n *Node) LastSeenAt(id identity.DeviceID) (time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, ok := n.lastSeenAt[id]
	return t, ok
}

// SetRelayEndpoints records the addresses on which a member accepts
// relays.
//
// Only a node that runs a trunk has these: the anchor announces its own
// relay listener, and it is the anchor that puts them into the member
// view so a requester can find a trunk to relay through.
//
// It takes the lock itself, so it must NOT be called from a path that
// already holds n.mu — Register does, and it writes the map directly for
// that reason. Calling this from Register deadlocks the package: a
// non-reentrant mutex, waited on by the goroutine that holds it.
func (n *Node) SetRelayEndpoints(id identity.DeviceID, eps []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.setRelayEndpointsLocked(id, eps)
}

// setRelayEndpointsLocked is the lock-free half. The caller holds n.mu.
func (n *Node) setRelayEndpointsLocked(id identity.DeviceID, eps []string) {
	if len(eps) == 0 {
		delete(n.relayEndpts, id)
		return
	}
	n.relayEndpts[id] = append([]string(nil), eps...)
}

// RelayEndpoints returns a copy of a member's relay addresses.
func (n *Node) RelayEndpoints(id identity.DeviceID) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.relayEndpts[id]...)
}

// Endpoints returns a copy of a device's current candidate addresses.
func (n *Node) Endpoints(id identity.DeviceID) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.endpts[id]...)
}

// LastSeen reports when a device last announced.
func (n *Node) LastSeen(id identity.DeviceID) (time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, ok := n.lastSeen[id]
	return t, ok
}

// Geo returns a member's self-reported location; ok is false when the
// member reported none.
func (n *Node) Geo(id identity.DeviceID) (GeoInfo, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	g, ok := n.geoInfo[id]
	return g, ok && g.has()
}

// DisplayName returns the member's self-reported label, or "" when it
// never reported one — the caller falls back to the device ID, so a
// view never shows a blank label.
func (n *Node) DisplayName(id identity.DeviceID) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.displayNames[id]
}

// Env returns the member's self-reported runtime environment, or nil
// when it never reported one — the caller hides the whole environment
// block instead of rendering empty rows.
func (n *Node) Env(id identity.DeviceID) *MemberEnv {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.envReports[id]
}

// Rtt returns the member's measured anchor round-trip in microseconds,
// or 0 when it never reported one — the caller shows "no measurement"
// rather than a fabricated number.
func (n *Node) Rtt(id identity.DeviceID) int64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.rtts[id]
}

// DisplayNameIDs lists every device that announced a name, in stable order.
func (n *Node) DisplayNameIDs() []identity.DeviceID {
	n.mu.Lock()
	defer n.mu.Unlock()
	ids := make([]identity.DeviceID, 0, len(n.displayNames))
	for id, d := range n.displayNames {
		if d != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// recordTeamLocked applies a device's announced team claim against the
// verified assignments. The caller holds n.mu.
//
// The rule is strict on purpose: a team_id is honoured ONLY when the node
// holds a valid, account-signed TeamAssignment for that device naming that
// team. Everything else — no assignment, a stale one naming another team,
// a forged claim — leaves the device 未归属 (unassigned). There is no
// default group to fall into: an unassigned device must stay visibly
// unassigned, which is the auditable outcome the MVP asked for.
func (n *Node) recordTeamLocked(id identity.DeviceID, teamID, teamName string) {
	if ta, ok := n.teamAssignments[id]; ok && ta.TeamID == teamID {
		// The claim matches a verified assignment. The registry's Name is
		// the account owner's display name and stays authoritative — the
		// announced team_name is only a fallback for devices on an anchor
		// whose registry predates the rename, so it fills an EMPTY name
		// and never overwrites the owner's.
		if t := n.teamRegistry[teamID]; t != nil && t.Name == "" && teamName != "" {
			t.Name = teamName
		}
		return
	}
	// Unmatched claim: the claim is NOT applied. (The announcement state
	// holds nothing for a team-less device; MemberView.TeamID stays
	// empty = 未归属.)
}

// SetTeamMembership installs the account's verified team registry and
// assignments. This is the account owner's path (cmesh team / team
// assign-device): the CLI signs with the account key, and the node never
// holds that key — so a node cannot forge an assignment, and a device's
// announced team claim without a matching assignment is ignored (未归属).
//
// Per-account and per-team bounds are enforced here: MaxTeamsPerAccount
// teams and MaxDevicesPerTeam devices per team. An operation that would
// exceed a bound returns an error and changes NOTHING (all-or-nothing).
func (n *Node) SetTeamMembership(teams []*identity.Team, assignments []*identity.TeamAssignment) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	// Verify every assignment BEFORE mutating state: a bad one must not
	// leave half a registry behind. The account binding is checked HERE,
	// at the node, because Verify cannot do it: an assignment carries the
	// signer's AccountPub inline, so it verifies fine in isolation — but
	// an assignment signed by ACCOUNT B must never grant membership in
	// ACCOUNT A's network (the security review's F3: the whole load path
	// relied on callers to check this and none did).
	for _, a := range assignments {
		if err := a.Verify(); err != nil {
			return err
		}
		if a.AccountID != n.members.AccountID {
			return fmt.Errorf("discovery: team assignment for device %s is signed by account %s, not this network's account %s", a.DeviceID, a.AccountID, n.members.AccountID)
		}
	}
	teamsByID := make(map[string]*identity.Team, len(teams))
	for _, t := range teams {
		teamsByID[t.TeamID] = t
	}
	if len(teamsByID) > MaxTeamsPerAccount {
		return fmt.Errorf("discovery: %d teams, max %d per account", len(teamsByID), MaxTeamsPerAccount)
	}
	perTeam := make(map[string]int, len(teamsByID))
	for _, a := range assignments {
		if _, ok := teamsByID[a.TeamID]; !ok {
			return fmt.Errorf("discovery: assignment for device %s references unknown team %s", a.DeviceID, a.TeamID)
		}
		perTeam[a.TeamID]++
	}
	for tid, count := range perTeam {
		if count > MaxDevicesPerTeam {
			return fmt.Errorf("discovery: team %s holds %d devices, max %d", tid, count, MaxDevicesPerTeam)
		}
	}
	registry := make(map[string]*identity.Team, len(teamsByID))
	for tid, t := range teamsByID {
		shallow := *t
		registry[tid] = &shallow
	}
	assigns := make(map[identity.DeviceID]*identity.TeamAssignment, len(assignments))
	for _, a := range assignments {
		shallow := *a
		assigns[a.DeviceID] = &shallow
	}
	n.teamRegistry = registry
	n.teamAssignments = assigns
	n.notifyAll()
	return nil
}

// TeamOf returns the verified team of a device; ok is false when the device
// is 未归属 (unassigned) — including when it announced a team that no
// valid assignment backs.
func (n *Node) TeamOf(id identity.DeviceID) (TeamMembership, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a, ok := n.teamAssignments[id]
	if !ok {
		return TeamMembership{}, false
	}
	m := TeamMembership{TeamID: a.TeamID}
	if t, ok := n.teamRegistry[a.TeamID]; ok && t.Name != "" {
		m.TeamName = t.Name
	}
	return m, true
}

// TeamRegistry lists every registered team, in stable TeamID order.
func (n *Node) TeamRegistry() []identity.Team {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]identity.Team, 0, len(n.teamRegistry))
	for _, t := range n.teamRegistry {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TeamID < out[j].TeamID })
	return out
}

// TeamMembership is a device's verified team as the node reports it.
type TeamMembership struct {
	TeamID   string
	TeamName string
}

// GeoIDs lists every device that reported a location, in stable order.
func (n *Node) GeoIDs() []identity.DeviceID {
	n.mu.Lock()
	defer n.mu.Unlock()
	ids := make([]identity.DeviceID, 0, len(n.geoInfo))
	for id, g := range n.geoInfo {
		if g.has() {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Subscribe registers one members stream for change notifications. The
// returned channel receives a value on every membership or endpoint change;
// the subscriber re-reads the state it needs. One channel per change keeps
// the protocol trivial and drops nothing.
//
// EVERY STREAM OF A DEVICE GETS ITS OWN CHANNEL, AND A LATER SUBSCRIBE
// CLOSES NOTHING. There used to be one channel per device, and a second
// Subscribe closed the first: right for a client that reconnected (its old
// stream belongs to a dead connection), wrong for a one-shot command run
// under a member's identity while its join process is up. The join
// process's stream was the one orphaned, its handler returned, and when
// the one-shot's own stream closed the device had no stream left — it went
// offline in every other member's view until the join process reconnected.
// Measured on one machine, loopback: ten one-shot commands under a
// member's identity, ten offline spells in another member's view, while
// the member's listener was up the whole time.
func (n *Node) Subscribe(id identity.DeviceID) (<-chan struct{}, func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ch := make(chan struct{}, 1)
	if n.subs[id] == nil {
		n.subs[id] = make(map[chan struct{}]struct{})
	}
	n.subs[id][ch] = struct{}{}
	// Buffered so notifyAll never blocks on a slow subscriber; a dropped
	// signal is fine because the next one re-triggers the read.
	unsub := func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		if set := n.subs[id]; set != nil {
			delete(set, ch)
			if len(set) == 0 {
				delete(n.subs, id)
			}
		}
	}
	return ch, unsub
}

func (n *Node) notifyAll() {
	for _, set := range n.subs {
		for ch := range set {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

// Sweep drops members whose heartbeat timed out and reports which were
// dropped. The caller (relay) pushes the change. Sweep does NOT remove them
// from the identity MemberList — membership and liveness are different
// things, and a member whose laptop slept for two minutes should not have to
// be re-approved. Only the reachability view expires.
func (n *Node) Sweep() []identity.DeviceID {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.now()
	var dropped []identity.DeviceID
	for id, t := range n.lastSeen {
		if now.Sub(t) > MemberTimeout {
			delete(n.lastSeen, id)
			delete(n.endpts, id)
			// The heartbeat horizon is the last word on when this device was
			// around; the endpoints go with it (the listener is presumed
			// gone), but the timestamp stays for the operator's view.
			n.lastSeenAt[id] = t
			dropped = append(dropped, id)
		}
	}
	if len(dropped) > 0 {
		n.notifyAll()
	}
	return dropped
}

// StreamCount reports how many members-stream connections are attached for
// id. Diagnostics/tests: a kicked slow consumer's detach shows up as the
// count dropping to zero, without waiting for the client to drain its own
// buffered bytes before noticing the close.
func (n *Node) StreamCount(id identity.DeviceID) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.streams[id]
}

// SetClock replaces the time source (tests).
func (n *Node) SetClock(f func() time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = f
}

// SetMembers replaces the membership source. This is the approval path: an
// operator adds a device's certificate to the list and hands the new list to
// the node; the swap itself pushes a change to every subscriber, because a
// membership change is exactly what they are watching for. The node does not
// merge or diff — it swaps wholesale, and Register's own membership backstop
// immediately starts consulting the new list.
func (n *Node) SetMembers(m *identity.MemberList) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.members = m
	n.notifyAll()
}

// OnlineSnapshot lists currently-online members with their endpoints.
type OnlineMember struct {
	DeviceID  identity.DeviceID
	Endpoints []string
	LastSeen  time.Time
}

// GeoInfo is a member's self-reported location as the node records it.
// Zero value = not reported.
type GeoInfo struct {
	Region string
	City   string
	Lat    float64
	Lng    float64
}

// hasGeo reports whether the info carries anything worth showing.
func (g GeoInfo) has() bool { return g.Region != "" || g.City != "" || g.Lat != 0 || g.Lng != 0 }

// Snapshot returns who is online right now, in stable (sorted) order.
//
// Presence here is LIVENESS, not history: a heartbeat older than
// MemberTimeout leaves the member out, even while its entry still sits in
// the node's maps because the sweep has not reached it yet — or its sweep
// scheduler is broken (measured on the studio anchor: a dead member read
// as "online" on the panel for over an hour because every consumer trusted
// presence in this slice). The bound is the SAME one BuildSnapshot applies,
// so every reader of this slice — the panel's online map, the probe API's
// endpoint lookup — answers one question with one rule.
func (n *Node) Snapshot() []OnlineMember {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.now()
	ids := make([]identity.DeviceID, 0, len(n.lastSeen))
	for id := range n.lastSeen {
		ids = append(ids, id)
	}
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
	out := make([]OnlineMember, 0, len(ids))
	for _, id := range ids {
		t := n.lastSeen[id]
		if now.Sub(t) > MemberTimeout {
			continue
		}
		out = append(out, OnlineMember{
			DeviceID:  id,
			Endpoints: append([]string(nil), n.endpts[id]...),
			LastSeen:  t,
		})
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
