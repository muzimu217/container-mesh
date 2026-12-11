// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Package discovery implements the mesh's discovery layer: who is a member,
// where they can be reached, and how that information propagates.
//
// Division of trust, restated from MESH-DESIGN §2.2 because it decides two
// choices below:
//
//   - The discovery node holds the member list in plaintext IN MEMORY and
//     must itself be a member. It has to read the list to verify signatures
//     and push updates. The constraint this buys is that whoever runs
//     discovery is trusted; a deployment that cannot trust any machine does
//     not run one.
//   - The node never carries user data. A compromise exposes membership
//     (IDs, addresses, public keys) — not traffic, and not any private key.
//
// This package imports identity (for member types) and wire (frame types);
// it must not import mesh or e2e.
package discovery

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// HeartbeatInterval is how often a client announces itself.
const HeartbeatInterval = 30 * time.Second

// MemberTimeout is how long the node holds a member after its last heartbeat.
// This is the FALLBACK liveness signal: the fast path is transport-level
// break detection (R-2.2, DESIGN.md §2.2), which fires in <=10 s. The
// heartbeat timeout only catches "connection alive but process hung".
const MemberTimeout = 90 * time.Second

// SweepInterval is how often the node checks for timeouts.
const SweepInterval = 15 * time.Second

// MemberAnnounce is what a device sends on every heartbeat: who I am and
// where I can be reached.
//
// Endpoints are candidate addresses, public and private. The receiver tries
// them in order when dialing; nothing here is authoritative.
//
// A member that is leaving says so in the SAME message (Leave). P-5b wants
// an explicit departure broadcast, and the announce path is the one path the
// discovery node authenticates, rate-limits and applies today — so the
// departure rides it instead of inventing a second endpoint (which would
// need a change in the frozen relay layer). The departure is a signed,
// timestamped announce like any other: a stranger cannot fake one.
type MemberAnnounce struct {
	DeviceID  identity.DeviceID `json:"device_id"`
	Endpoints []string          `json:"endpoints"`
	Timestamp time.Time         `json:"timestamp"`
	// Leave marks this message as an explicit graceful departure (P-5b).
	// The node ends the member's presence and pushes the new view.
	Leave bool `json:"leave,omitempty"`
	// Session names the presence session the departure ends: the Unix
	// nanoseconds of the announce that established it (the member's own
	// clock, so no clock skew is involved). A departure for an OLDER
	// session is ignored: the member reconnected after that session
	// began, and the late message belongs to a connection that is already
	// gone (the reconnect race).
	Session int64 `json:"session,omitempty"`
	// View is the member-list version the sender last saw. It says which
	// membership generation the member believed it was leaving; the node
	// does not act on it, it is carried for diagnostics.
	View uint64 `json:"view,omitempty"`
	// GeoRegion/GeoCity/GeoLat/GeoLng are OPTIONAL location data. They
	// travel in the announce because the announce is the only channel a
	// member has to publish anything about itself, and they are signed with
	// the rest: a captured announce must not be editable to say the device
	// sits somewhere it does not. Empty strings / 0,0 mean "not reported":
	// an old client sends none of these keys (omitempty), and an announce
	// from it keeps the exact bytes it had before the fields existed, so
	// the signature compatibility with the previous protocol version holds
	// (C-4: no version bump, no broken signature). A genuine (0,0) coordinate
	// is indistinguishable from "not reported", which is the honest state:
	// 0,0 is in the Gulf of Guinea and no deployment lives there.
	GeoRegion string  `json:"geo_region,omitempty"`
	GeoCity   string  `json:"geo_city,omitempty"`
	GeoLat    float64 `json:"geo_lat,omitempty"`
	GeoLng    float64 `json:"geo_lng,omitempty"`
	// DisplayName is the OPTIONAL human-readable label a device publishes
	// for itself, for the same reason the geo fields travel in the
	// announce: the announce is the only channel a member has to publish
	// anything about itself, and a name that traveled unsigned could be
	// edited in transit to rename the device. Empty means "not reported":
	// an old client sends no such key (omitempty), and everyone else falls
	// back to the device ID — a view never shows a blank label.
	DisplayName string `json:"display_name,omitempty"`
	// Env is the OPTIONAL self-report of the device's own runtime
	// environment — the facts its own process can read without privilege
	// (build version, container runtime detection, uid, effective
	// capabilities, cgroup memory limit, working directory, and the
	// machine's static hardware spec: hostname, cores, total memory and
	// the state directory's disk). It exists so
	// the panel's environment block shows MEASURED values instead of rows
	// of "not collected": a fact the member cannot honestly report has no
	// key at all, and a member that sends no Env leaves the whole block
	// out of every view. Like the name, it is part of the signed range: a
	// captured announce must not be editable to claim the device runs
	// with fewer privileges than it does.
	Env *MemberEnv `json:"env,omitempty"`
	// RttMicros is the member's MEASURED round-trip time to its anchor,
	// in microseconds: the member times every heartbeat's send→ACK and
	// reports the PREVIOUS beat's measurement here (one beat stale, which
	// the panel labels). It is the panel's basic probe datum — a real
	// number from a real exchange, never a synthesized estimate. Zero (no
	// key) until the first heartbeat completes; the anchor's own row
	// carries none (loopback numbers would flatter the map).
	RttMicros int64 `json:"rtt_micros,omitempty"`
	// RelayEndpoints are the addresses on which the sender ACCEPTS
	// RELAYS, as opposed to direct connections.
	//
	// Only a node that runs a relay trunk has these. They travel in the
	// announce because the announce is the only channel a member has to
	// publish an address: the member view is built from what members
	// announce.
	//
	// They are separate from Endpoints because a relay session speaks its
	// own ALPN, and a requester that wants to reach a target through a
	// trunk has to dial the RIGHT endpoint list.
	//
	// The separation is by PROTOCOL, not by PORT: in the default shape
	// the relay rides on the same socket as the direct link (ALPN is
	// negotiated per connection), and the two lists hold the same
	// addresses. The field stays because an operator can still put the
	// relay on a port of its own (--relay-port), and then the two lists
	// differ.
	RelayEndpoints []string `json:"relay_endpoints,omitempty"`
	// TeamID/TeamName are the device's OPTIONAL self-reported team
	// (用户组) membership. TeamID is the stable identifier the account's
	// signed TeamAssignment references; TeamName is display-only. Like the
	// geo fields they travel in the announce because the announce is the
	// only channel a member has to publish anything about itself, and they
	// are signed with the rest: a captured announce must not be editable
	// to move a device into a team it never joined. An old client sends
	// neither key (omitempty) and keeps the exact announce bytes it always
	// produced (C-4).
	//
	// The node only records what a device carrying a VALID team
	// assignment claimed: see SetTeamMembership — an announce whose
	// team_id does not match a verified assignment for that device is
	// recorded as 未归属 (no team), never silently accepted.
	TeamID   string `json:"team_id,omitempty"`
	TeamName string `json:"team_name,omitempty"`
}

// Errors from announce validation. Each is distinct so the node can answer
// with the reason rather than a blanket 403.
var (
	// ErrAnnounceNotMember: the device is not in the member list. This is the
	// R-2.4 gate — a stranger who learns the discovery node's address still
	// cannot inject itself, because it cannot obtain membership.
	ErrAnnounceNotMember = errors.New("discovery: device is not a member")
	// ErrAnnounceBadSignature: the signature does not verify against the
	// device key recorded in the member list.
	ErrAnnounceBadSignature = errors.New("discovery: announce signature invalid")
	// ErrAnnounceStale: the timestamp is too far from now. Bounds replay of a
	// captured announce (which would otherwise let a removed device keep a
	// stale presence alive).
	ErrAnnounceStale = errors.New("discovery: announce timestamp outside window")
	// ErrAnnounceBadEndpoint: an endpoint is not host:port.
	ErrAnnounceBadEndpoint = errors.New("discovery: malformed endpoint")
	// ErrAnnounceBadDisplayName: the announced name is too long or carries
	// control characters (a log-injection vector, same rule as endpoints).
	ErrAnnounceBadDisplayName = errors.New("discovery: malformed display name")
	// ErrAnnounceBadTeamName: the announced team name is too long, not
	// valid UTF-8, or carries control characters (same rule as display
	// names).
	ErrAnnounceBadTeamName = errors.New("discovery: malformed team name")
)

// AnnounceClockSkew bounds how far an announce timestamp may sit from the
// receiver's clock. Five seconds absorbs normal NTP drift without letting a
// replayed announce pass as fresh indefinitely.
const AnnounceClockSkew = 5 * time.Second

// MaxEndpoints bounds the candidate list. A device with hundreds of
// candidates is either broken or hostile; both are rejected rather than
// stored.
const MaxEndpoints = 16

// MaxDisplayNameLen bounds an announced name. A name is one short human
// label, not a free-text field; 64 runes covers any sane operator choice.
const MaxDisplayNameLen = 64

// MaxTeamNameLen bounds an announced team name (bytes). A team name is one
// short human label like a display name; 64 bytes covers any sane choice.
const MaxTeamNameLen = 64

// MaxTeamsPerAccount bounds how many teams one account may register.
const MaxTeamsPerAccount = 16

// MaxDevicesPerTeam bounds how many devices one team may hold.
const MaxDevicesPerTeam = 64

// validTeamName reports whether a team name is showable: valid UTF-8,
// within the byte budget, no control characters.
func validTeamName(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > MaxTeamNameLen || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// Validate performs every check the node does before an announce updates
// state. It is exported so the client side can pre-check its own announce
// (cheaper than a round trip to be told).
//
// membership supplies the recorded device key; nil key means not a member.
func (a MemberAnnounce) Validate(memberKey ed25519.PublicKey, sig []byte, now time.Time) error {
	if now.Sub(a.Timestamp) > AnnounceClockSkew || a.Timestamp.Sub(now) > AnnounceClockSkew {
		return ErrAnnounceStale
	}
	if len(a.Endpoints) > MaxEndpoints {
		return fmt.Errorf("%w: %d endpoints, max %d", ErrAnnounceBadEndpoint, len(a.Endpoints), MaxEndpoints)
	}
	seen := make(map[string]bool, len(a.Endpoints))
	for _, e := range a.Endpoints {
		if !validEndpoint(e) {
			return fmt.Errorf("%w: %q", ErrAnnounceBadEndpoint, e)
		}
		if seen[e] {
			return fmt.Errorf("%w: duplicate %q", ErrAnnounceBadEndpoint, e)
		}
		seen[e] = true
	}
	if len(a.DisplayName) > MaxDisplayNameLen || strings.ContainsFunc(a.DisplayName, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return ErrAnnounceBadDisplayName
	}
	if !validTeamName(a.TeamName) {
		return fmt.Errorf("%w: %q", ErrAnnounceBadTeamName, a.TeamName)
	}
	if memberKey == nil {
		return ErrAnnounceNotMember
	}
	// ed25519.Verify panics on a wrong-length public key rather than returning
	// an error (verified empirically), so the length check is load-bearing,
	// not decorative. A malformed member record that reaches the list turns a
	// validation call into a crash.
	if len(memberKey) != ed25519.PublicKeySize {
		return ErrAnnounceBadSignature
	}
	if !identity.VerifyDevice(memberKey, a.signable(), sig) {
		return ErrAnnounceBadSignature
	}
	return nil
}

// signable is the exact byte range the signature covers. Marshaling the
// struct without the signature (which lives outside it) is deterministic:
// every field has a fixed JSON shape.
//
// The LEAVE fields are part of the signed range: a captured announce must
// not be convertible into a departure by whoever is in the path. They are
// omitempty, so a NORMAL announce keeps the exact bytes it had before the
// departure existed — an anchor running the older code still verifies a new
// client's heartbeats, and a new anchor still verifies an old client's
// (C-4: no version bump, no broken signature).
func (a MemberAnnounce) signable() []byte {
	// Re-marshal through a fixed field order to avoid depending on struct
	// field order staying stable across refactors.
	b, _ := jsonMarshal(struct {
		DeviceID  identity.DeviceID `json:"device_id"`
		Endpoints []string          `json:"endpoints"`
		Timestamp time.Time         `json:"timestamp"`
		Leave     bool              `json:"leave,omitempty"`
		Session   int64             `json:"session,omitempty"`
		View      uint64            `json:"view,omitempty"`
		// Geo fields are part of the signed range for the same reason the
		// relay endpoints are: a captured announce must not be edited to
		// place the device somewhere it is not.
		GeoRegion string  `json:"geo_region,omitempty"`
		GeoCity   string  `json:"geo_city,omitempty"`
		GeoLat    float64 `json:"geo_lat,omitempty"`
		GeoLng    float64 `json:"geo_lng,omitempty"`
		// The display name is part of the signed range for the same reason
		// the geo fields are: a captured announce must not be editable to
		// rename the device into someone else's.
		DisplayName string `json:"display_name,omitempty"`
		// The environment report is part of the signed range too: a
		// captured announce must not be editable to claim the device runs
		// with fewer (or more) privileges than it does.
		Env *MemberEnv `json:"env,omitempty"`
		// The measured anchor RTT is part of the signed range like the
		// rest of the self-report: a captured announce must not be
		// editable to flatter (or slander) a member's latency.
		RttMicros int64 `json:"rtt_micros,omitempty"`
		// The team claim is part of the signed range too: the node only
		// HONOURS a claim backed by a verified assignment, but the signed
		// announce must still carry what the member actually said — a
		// captured announce must not be editable to move the device into
		// someone else's team (or to smear a name onto the audit trail).
		TeamID   string `json:"team_id,omitempty"`
		TeamName string `json:"team_name,omitempty"`
		// RelayEndpoints are part of the signed range for the same reason
		// the departure fields are: a captured announce must not be
		// edited to point a requester at an attacker's relay endpoint.
		RelayEndpoints []string `json:"relay_endpoints,omitempty"`
	}{a.DeviceID, a.Endpoints, a.Timestamp, a.Leave, a.Session, a.View, a.GeoRegion, a.GeoCity, a.GeoLat, a.GeoLng, a.DisplayName, a.Env, a.RttMicros, a.TeamID, a.TeamName, a.RelayEndpoints})
	return b
}

// MemberEnv is what a member can honestly say about its own runtime
// environment, read once at join startup from files its own process may
// read. Every field is optional in the JSON sense: a fact the platform
// cannot provide (cgroup limits on macOS, capabilities on Windows) has no
// key at all, so the reader can tell "not reported" from "reported false"
// — the difference between a Mac and a container claiming zero caps.
type MemberEnv struct {
	// Version is the client build identity (the short commit SHA the
	// binary was built from), so the panel can show which build each
	// member actually runs.
	Version string `json:"version,omitempty"`
	// Runtime is the container runtime detection: "docker", "podman",
	// "containerd" or "" for a bare host. Detection is marker files and
	// cgroup lines — best effort by nature, and the field says so
	// downstream rather than claiming certainty.
	Runtime string `json:"runtime,omitempty"`
	// Root is true when the process runs as uid 0. Zero privilege is the
	// product's core claim (N-1): the panel shows this measured instead
	// of asserted. A pointer because false is a REPORTED fact, not an
	// absent one — omitempty on a plain bool would erase it.
	Root *bool `json:"root,omitempty"`
	// CapNetAdmin reports whether CAP_NET_ADMIN sits in the process's
	// effective set (Linux only; nil on every other platform — nil means
	// "not reported here", never false).
	CapNetAdmin *bool `json:"cap_net_admin,omitempty"`
	// Tun reports whether /dev/net/tun could be opened (Linux only; nil
	// elsewhere).
	Tun *bool `json:"tun,omitempty"`
	// MemMaxBytes is the cgroup v2 memory.max of the member's cgroup (0 =
	// no limit readable). The panel renders it in MiB.
	MemMaxBytes uint64 `json:"mem_max_bytes,omitempty"`
	// Workdir is the join process's working directory.
	Workdir string `json:"workdir,omitempty"`
	// OSArch is the build's GOOS/GOARCH, e.g. "linux/amd64".
	OSArch string `json:"os_arch,omitempty"`
	// The four fields below are the STATIC hardware spec — facts that do
	// not change for the life of the process (the machine, not its current
	// load). Like everything else in the report they are read once at join
	// and cached, and a fact the platform cannot provide has no key: an
	// unreadable hostname/memory source leaves the field empty/zero, which
	// omitempty turns into an absent key — never a fabricated value.
	//
	// They are part of the signed range automatically: the env block
	// travels as one pointer and is marshalled wholesale into signable(),
	// so a spec claim is as unforgeable as a privilege claim.
	// Hostname is the machine name the OS reports (os.Hostname).
	Hostname string `json:"hostname,omitempty"`
	// CPUCores is the number of logical CPUs visible to the process
	// (runtime.NumCPU). Every platform provides it.
	CPUCores int `json:"cpu_cores,omitempty"`
	// MemTotalBytes is the machine's TOTAL physical memory (Linux:
	// /proc/meminfo MemTotal; macOS: sysctl hw.memsize). This is the
	// host's spec, deliberately distinct from MemMaxBytes above, which is
	// the cgroup limit. Absent where no source is readable (Windows).
	MemTotalBytes uint64 `json:"mem_total_bytes,omitempty"`
	// DiskTotalBytes is the total capacity of the filesystem holding the
	// member's working directory (statfs; Linux and macOS). Absent on
	// Windows.
	DiskTotalBytes uint64 `json:"disk_total_bytes,omitempty"`
}

// Sign produces the signature over signable with the device key.
func (a MemberAnnounce) Sign(dev *identity.Device) []byte {
	return dev.Sign(a.signable())
}

// validEndpoint checks the host:port shape. It deliberately does NOT
// resolve: whether an address is reachable is the dialer's problem, and DNS
// here would make validation depend on a network the discovery node should
// not need for a syntactic check.
func validEndpoint(e string) bool {
	if e == "" || len(e) > 253 {
		return false
	}
	host, port, err := net.SplitHostPort(e)
	if err != nil || host == "" {
		return false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return false
	}
	// Reject anything with a scheme or path: an endpoint is not a URL, and
	// accepting "ws://x/y" here would smuggle a second syntax in.
	if strings.ContainsAny(e, "/?#") {
		return false
	}
	// Reject control characters anywhere in the endpoint. These reach logs
	// and terminals downstream (found by an external security review:
	// "evil\nFAKE:80" passed, which is a log-injection vector).
	for _, r := range e {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	// Reject the empty local-part forms that SplitHostPort tolerates.
	if strings.HasPrefix(host, "@") || strings.Contains(host, " ") {
		return false
	}
	return true
}

// allowedDiscoveryHost applies the outbound-address policy to a literal IP
// or hostname used as a discovery server. Hostnames are syntax-checked only;
// callers that dial them must use an egress policy that revalidates resolved
// addresses before connecting.
//
// privateAllowed relaxes the literal-address half of the policy so a
// PRIVATE deployment can be reached: a self-hosted mesh on a LAN addresses
// its anchor by a private address (10.0.0.5, 192.168.1.10), and the
// default policy refuses it — so the join cannot even be enrolled, let
// alone reach it.
//
// The relaxation is deliberately NARROW: it lets private, loopback and
// link-local addresses through, and it still refuses the reserved and
// documentation ranges, which are never a real deployment target. The
// deeper check — what a hostname RESOLVES to — is the egress policy's job,
// and it is relaxed by the same switch, because a private anchor is
// usually reached by NAME (mesh-anchor.internal), and a name that resolves
// to a private address must be allowed too.
//
// What this switch does NOT relax: a hostname that resolves to a loopback
// address is still refused unless the caller asked for private
// deployments. That keeps the SSRF finding of round 56 closed for the
// default path — a malicious discovery node cannot make a client dial
// 127.0.0.1 — while opening the door for the private deployment the
// operator explicitly asked for.
func allowedDiscoveryHost(host string) bool {
	return allowedDiscoveryHostWith(host, false)
}

// allowedDiscoveryHostWith is the switchable form.
func allowedDiscoveryHostWith(host string, privateAllowed bool) bool {
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		// "localhost" is a name, not an address, and it always means the
		// local machine. A private deployment does not use it.
		return false
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if privateAllowed {
			return allowedPrivateIP(ip)
		}
		return isPublicRoutableIP(ip)
	}
	return true
}

// allowedPrivateIP reports whether an address may be used by a deployment
// that opted into private networking.
//
// Everything the public policy refuses stays refused EXCEPT the ranges that
// a real private deployment uses: private (10/8, 172.16/12, 192.168/16),
// loopback (a same-host anchor) and link-local. The reserved and
// documentation ranges are still refused: they are never a deployment
// target, and allowing them would open the SSRF hole the default policy
// closes.
func allowedPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	if ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	return !isReservedIP(ip)
}

func isPublicRoutableIP(ip net.IP) bool {
	return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast() &&
		!isReservedIP(ip)
}

// isReservedIP covers special-use ranges that net.IP does not expose through
// a single predicate, including TEST-NET, benchmarking, and IPv6 documentation
// addresses. The ranges are intentionally explicit so the policy stays stable
// across Go releases.
func isReservedIP(ip net.IP) bool {
	reserved := []struct {
		net  string
		mask int
	}{
		{"0.0.0.0", 32},
		{"192.0.0.0", 24},
		{"192.0.2.0", 24},
		{"198.18.0.0", 15},
		{"198.51.100.0", 24},
		{"203.0.113.0", 24},
		{"240.0.0.0", 4},
		{"100.64.0.0", 10},
		{"2001:db8::", 32},
		{"2001:20::", 28},
		{"2001:2::", 48},
	}
	for _, r := range reserved {
		base := net.ParseIP(r.net)
		bits := 128
		if base.To4() != nil {
			base = base.To4()
			bits = 32
		}
		netw := net.IPNet{IP: base, Mask: net.CIDRMask(r.mask, bits)}
		if netw.Contains(ip) {
			return true
		}
	}
	return false
}

// Invite is the join token. It carries NO secret: only the account ID (so
// the joiner knows which network), a discovery node address, and the
// account public key (so the joiner can verify the certificate it is about
// to be asked for).
//
// Actually joining still requires an existing member's approval (R-1.5):
// possession of an invite lets you ASK, not ENTER.
type Invite struct {
	AccountID      identity.DeviceID `json:"account_id"`
	AccountPub     ed25519.PublicKey `json:"account_pub"`
	DiscoveryAddrs []string          `json:"discovery_addrs"`
	IssuedAt       time.Time         `json:"issued_at"`
}

// EncodeInvite renders the invite as a shareable string.
func EncodeInvite(inv Invite) (string, error) {
	v := url.Values{}
	v.Set("acct", string(inv.AccountID))
	v.Set("k", string(inv.AccountPub))
	for _, a := range inv.DiscoveryAddrs {
		v.Add("disc", a)
	}
	v.Set("at", inv.IssuedAt.UTC().Format(time.RFC3339))
	return "cmesh://join?" + v.Encode(), nil
}

// DecodeInvite parses an invite string. Malformed input yields an error
// rather than a partial invite.
//
// The addresses in an invite are validated under the STRICT origin
// policy: an invite is attacker-controllable input, so a private address
// in one is refused. Use DecodeInviteWith when the caller has the
// operator's private-deployment switch on.
func DecodeInvite(s string) (Invite, error) {
	return DecodeInviteWith(s, false)
}

// DecodeInviteWith parses an invite string, with the private-address
// policy switched.
//
// The private-deployment switch (CMESH_ALLOW_PRIVATE_DISCOVERY) relaxes
// the outbound address policy so a LAN anchor can be reached. It used to
// apply ONLY to the client's own configuration — the addresses it was
// given — and NOT to the addresses inside an INVITE, because the invite
// was decoded through the unswitchable form.
//
// That left a private deployment half-broken: the switch was exported,
// the credential join worked, and the INVITE join still refused the very
// address the operator had just configured ("bad invite: discovery:
// malformed endpoint"). The error pointed at the invite's shape, not at
// the switch that would have allowed it.
//
// The two forms are genuinely different inputs: the client's own
// configuration comes from the operator, while an invite can be
// forwarded or pasted anywhere. So the invite keeps the strict policy by
// default, and the operator's explicit switch is what relaxes it.
func DecodeInviteWith(s string, privateAllowed bool) (Invite, error) {
	if !strings.HasPrefix(s, "cmesh://join?") {
		return Invite{}, errors.New("discovery: not a cmesh invite")
	}
	u, err := url.Parse(s)
	if err != nil {
		return Invite{}, err
	}
	q := u.Query()
	var inv Invite
	inv.AccountID = identity.DeviceID(q.Get("acct"))
	if !inv.AccountID.Valid() {
		return Invite{}, errors.New("discovery: invite has a malformed account id")
	}
	k := q.Get("k")
	if k == "" {
		return Invite{}, errors.New("discovery: invite has no account key")
	}
	if len(k) != ed25519.PublicKeySize {
		return Invite{}, errors.New("discovery: invite account key has wrong length")
	}
	inv.AccountPub = ed25519.PublicKey(k)
	// The count cap mirrors MaxEndpoints: an invite is the same class of
	// attacker-controllable list, and an unbounded append is a memory
	// amplification face (external review finding).
	if len(q["disc"]) > MaxEndpoints {
		return Invite{}, fmt.Errorf("%w: invite has %d discovery addresses, max %d",
			ErrAnnounceBadEndpoint, len(q["disc"]), MaxEndpoints)
	}
	for _, a := range q["disc"] {
		// Discovery addresses are server origins, so they use the stricter
		// origin policy applied by the client. Keep the original spelling in
		// the invite after validating it.
		if _, err := normalizeBaseURLWith(a, privateAllowed); err != nil {
			return Invite{}, fmt.Errorf("%w: %q", ErrAnnounceBadEndpoint, a)
		}
		inv.DiscoveryAddrs = append(inv.DiscoveryAddrs, a)
	}

	if len(inv.DiscoveryAddrs) == 0 {
		return Invite{}, errors.New("discovery: invite has no discovery address")
	}
	at := q.Get("at")
	if at == "" {
		return Invite{}, errors.New("discovery: invite has no issue time")
	}
	inv.IssuedAt, err = time.Parse(time.RFC3339, at)
	if err != nil {
		return Invite{}, errors.New("discovery: invite issue time is not RFC3339")
	}
	return inv, nil
}
