// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// Stage-one multi-network join: ONE process joins SEVERAL networks at once,
// each with its own credential, its own device identity, its own discovery
// session and its own graceful leave (docs/design/M5-EXECUTION.md §4.5 W3,
// docs/design/MULTI-HOMING.md §3/§5/§9 stage one).
//
// What this deliberately does NOT do (stage two and later):
//   - no shared direct-link listener: several networks in one process are
//     PURE OUTBOUND. Inbound links to a multi-network process need the
//     per-handshake certificate routing (SNI), which is the core listener
//     change stage one explicitly avoids.
//   - no per-group direct endpoint overrides. Each network may use its own
//     outbound relay connection to receive sessions.
//
// The outbound side needs no mesh-package changes at all: every dial
// carries its identity as a parameter (DialConfig.Device /
// DialRelaySession's dev), so group A's commands present group A's
// certificate and group A's view — internal/mesh/direct.go builds the TLS
// config per call, and there is no process-wide identity to leak.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// enrollTransport is the transport the enrollment request uses. Production
// builds the outbound-policy transport; a test injects one through the same
// hook the discovery client uses (nil in production — the policy stays).
func enrollTransport() http.RoundTripper {
	if discoveryClientTransportHook.httpClient != nil {
		return discoveryClientTransportHook.httpClient.Transport
	}
	return nil
}

// networkViewPrefix renders the per-network log prefix. The single-network
// join passes "" and prints exactly what it has always printed; a
// multi-network join prefixes every line with its network name so N
// interleaved view streams stay readable.
func networkViewPrefix(label string) string {
	if label == "" {
		return ""
	}
	return "[" + label + "] "
}

// printNetworkSnapshot prints the member view the client holds. label ""
// keeps the single-network join's historic format.
//
// Prints go through stderrSink(), not os.Stderr directly: this function
// runs inside the RESIDENT member goroutine, which outlives the command
// that spawned it — and the test fixtures restore os.Stderr while that
// goroutine is still printing (race-detector report: CI run
// 50429573206, TestARevokedDeviceIsToldItWasRemoved). stderrSink() is
// the atomic indirection the rest of the resident print paths already
// use
// (discovery.go:2758).
func printNetworkSnapshot(cl *discovery.Client, dev *identity.Device, label string) {
	snap := cl.Snapshot()
	if snap == nil {
		return
	}
	pre := networkViewPrefix(label)
	fmt.Fprintf(stderrSink(), "%snetwork view v%d: %d member(s)\n", pre, snap.Version, len(snap.Members))
	for id, mv := range snap.Members {
		mark := ""
		if dev != nil && id == dev.ID() {
			mark = " (this device)"
		}
		state := "offline"
		if mv.Online {
			state = "online"
		}
		eps := ""
		if len(mv.Endpoints) > 0 {
			eps = "  " + strings.Join(mv.Endpoints, ",")
		}
		fmt.Fprintf(stderrSink(), "%s  %-16s %s%s%s\n", pre, id, state, eps, mark)
	}
}

// networkViewSig covers membership version AND each member's endpoint set:
// endpoints arrive via same-version pushes (announce updates do not bump
// the member-list version), and a member gaining its first dialable
// endpoint is exactly when the user needs the reprint.
func networkViewSig(cl *discovery.Client) string {
	snap := cl.Snapshot()
	if snap == nil {
		return ""
	}
	ids := make([]string, 0, len(snap.Members))
	for id, mv := range snap.Members {
		state := "0"
		if mv.Online {
			state = "1"
		}
		eps := append([]string(nil), mv.Endpoints...)
		sort.Strings(eps)
		ids = append(ids, fmt.Sprintf("%s:%s:%v", id, state, eps))
	}
	sort.Strings(ids)
	return fmt.Sprintf("v%d|%s", snap.Version, strings.Join(ids, ","))
}

// refuseSharedIdentity refuses a join that would put the SAME device key
// into two of this machine's networks. Two networks sharing one key breaks
// the revocation blast radius this feature exists for: revoking the device
// in one network would demand a rekey in the other, because the certificate
// that authority revoked is the same one the other network pins. Separate
// keys per network are the whole point — and the passphrase check is best
// effort by design: a network whose device file answers to a DIFFERENT
// passphrase simply cannot be compared here and is skipped.
// Use the identity already loaded under the join lock. Loading it a second
// time would allocate another Argon2 workspace during startup.
func refuseSharedIdentity(root, dir, network, pass string, own identity.DeviceID) error {
	var others []string
	if root != dir {
		others = append(others, root)
	}
	groupsRoot := filepath.Join(root, networkLayoutDir)
	if ents, err := os.ReadDir(groupsRoot); err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			gdir := filepath.Join(groupsRoot, e.Name())
			if gdir == dir {
				continue
			}
			others = append(others, gdir)
		}
	}
	for _, other := range others {
		odev, err := identity.LoadDevice(identity.IdentityPath(other, identity.DeviceFileName), pass)
		if err != nil {
			continue
		}
		if own == odev.ID() {
			oname := filepath.Base(other)
			if other == root {
				oname = defaultNetworkName
			}
			return fmt.Errorf(
				"network %s would hold the same device identity (%s) as network %s: one key per network, "+
					"or revoking the device in one network could not spare the other", network, own, oname)
		}
	}
	return nil
}

// joinAnnounceOpts carries the process-wide self-reported labels a join
// announces into EVERY network it enters: the name and location describe
// the MACHINE, while each network gets its own device identity (stage one
// has one label per machine, not per identity).
type joinAnnounceOpts struct {
	DisplayName string
	Geo         discovery.GeoInfo
}

// parseJoinNetworkTrunk parses one --network-trunk flag value:
//
//	<name>=<endpoint>,<trunk-device-id>
//
// The name must match an existing --network spec (checked when the trunks
// are attached); the endpoint is the trunk's UDP address, and the trunk
// device ID is pinned against the join (same rule as --relay-trunk-id: a
// member that does not know which anchor it is joining must not join an
// arbitrary one).
func parseJoinNetworkTrunk(value string) (name, endpoint, trunkID string, err error) {
	eq := strings.Index(value, "=")
	if eq < 0 {
		return "", "", "", fmt.Errorf(
			"--network-trunk needs <name>=<endpoint>,<trunk-device-id> (got %q: no name separator)", value)
	}
	name, rest := value[:eq], value[eq+1:]
	if err := validNetworkName(name); err != nil {
		return "", "", "", fmt.Errorf("--network-trunk %s: %w", name, err)
	}
	comma := strings.Index(rest, ",")
	if comma < 0 {
		return "", "", "", fmt.Errorf(
			"--network-trunk %s needs <endpoint>,<trunk-device-id> (got %q: no trunk device ID)", name, rest)
	}
	endpoint, trunkID = rest[:comma], rest[comma+1:]
	if endpoint == "" || trunkID == "" {
		return "", "", "", fmt.Errorf(
			"--network-trunk %s needs both an endpoint and a trunk device ID (got %q)", name, rest)
	}
	if err := validateNetworkTrunk(endpoint, trunkID); err != nil {
		return "", "", "", fmt.Errorf("--network-trunk %s: %w", name, err)
	}
	return name, endpoint, trunkID, nil
}

// Check the same pair on initial join and re-entry, without doing DNS I/O.
func validateNetworkTrunk(endpoint, trunkID string) error {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || host == "" || strings.ContainsAny(host, " \t\r\n/\\,?#@") {
		return fmt.Errorf("expected a relay host:port, got %q", endpoint)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return errors.New("relay port must be a number from 1 to 65535")
	}
	if !identity.DeviceID(trunkID).Valid() {
		return fmt.Errorf("%q is not a valid trunk device ID", trunkID)
	}
	return nil
}

// attachTrunks merges parsed --network-trunk values into the network specs.
// A trunk for a name that has no --network spec is a usage error: a trunk
// silently attached to nothing would never connect, and the operator would
// only find out from a peer's side.
func attachTrunks(specs []joinNetworkSpec, trunkValues []string) ([]joinNetworkSpec, error) {
	if len(trunkValues) == 0 {
		return specs, nil
	}
	byName := make(map[string]string, len(trunkValues))
	for _, v := range trunkValues {
		name, endpoint, trunkID, err := parseJoinNetworkTrunk(v)
		if err != nil {
			return nil, err
		}
		if _, dup := byName[name]; dup {
			return nil, fmt.Errorf("--network-trunk %s given twice: one network carries one trunk", name)
		}
		byName[name] = endpoint + "," + trunkID
	}
	out := make([]joinNetworkSpec, len(specs))
	copy(out, specs)
	for i := range out {
		if tr, ok := byName[out[i].Name]; ok {
			comma := strings.Index(tr, ",")
			out[i].TrunkEndpoint, out[i].TrunkID = tr[:comma], tr[comma+1:]
			delete(byName, out[i].Name)
		}
	}
	var orphans []string
	for name := range byName {
		orphans = append(orphans, name)
	}
	if len(orphans) > 0 {
		sort.Strings(orphans)
		return nil, fmt.Errorf(
			"--network-trunk names a network no --network flag joins: %s (a trunk without its network would silently never connect)",
			strings.Join(orphans, ", "))
	}
	return out, nil
}

// runJoinMultiNetwork joins every named network from THIS process, one
// goroutine each. A network whose entry fails before it is a member cancels
// the others (fail fast: half a multi-network join is worse than none — the
// operator believes the machine is in networks it never reached). Networks
// that ARE members leave gracefully when the process lifetime ends or when
// a sibling's failure cancels the shared context.
func runJoinMultiNetwork(ctx context.Context, root string, specs []joinNetworkSpec, pass string, opts joinAnnounceOpts, noExec bool, updateAck bool, updateSource string) error {
	if len(specs) == 0 {
		return errors.New("no networks to join")
	}
	// M5-29: the same start-of-run bookkeeping the single-network join
	// does — one process, one update marker, and it lives at the state
	// root no matter how many networks this process serves.
	updateBootCheck(root)
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	// The renewal-off warning a bare re-entry prints (D-1) is held behind
	// EVERY network's first announce verdict, not just its own. The anchor's
	// not-member hint and this warning both end in the same rejoin command,
	// and the operator reading the first lines of a restart must get the
	// hint's full recovery paragraph before any summary line that repeats
	// the command: the hint is printed inside the announce loop BEFORE its
	// verdict fires OnAnnounceVerdict (same goroutine, same order), so
	// waiting for all verdicts here puts every renewal-off warning strictly
	// after every hint. A network that fails before it has a client never
	// sends a verdict; the fail-fast cancel below closes the wait through
	// its own select so nothing is left blocking.
	verdicts := make(chan struct{}, len(specs))
	allVerdicts := make(chan struct{})
	go func() {
		defer close(allVerdicts)
		for i := 0; i < len(specs); i++ {
			select {
			case <-verdicts:
			case <-runCtx.Done():
				return
			}
		}
	}()
	notifyVerdict := func() {
		select {
		case verdicts <- struct{}{}:
		default:
		}
	}
	// One result per group, including success. A separate completion signal
	// could win the select while the last error was still buffered.
	results := make(chan error, len(specs))
	for _, spec := range specs {
		go func(spec joinNetworkSpec) {
			results <- runJoinNetworkGroup(runCtx, root, spec, pass, opts, noExec, updateAck, updateSource, notifyVerdict, allVerdicts)
		}(spec)
	}
	var firstErr error
	var deadline <-chan time.Time
	stopping := runCtx.Done()
	for remaining := len(specs); remaining > 0; {
		select {
		case err := <-results:
			remaining--
			if err != nil && firstErr == nil {
				firstErr = err
				runCancel()
			}
		case <-stopping:
			stopping = nil
			deadline = time.After(gracefulLeaveTimeout + 5*time.Second)
		case <-deadline:
			if firstErr != nil {
				return firstErr
			}
			return fmt.Errorf("timed out waiting for %d network(s) to leave", remaining)
		}
	}
	return firstErr
}

// joinedByCredentialRecord says whether a device re-entering a network from
// its saved configuration is one the re-enroll command brings back — a
// device that enrolled with a team credential.
//
// The answer decides whether the discovery client may read a 401
// not-member as a LOST membership and print the rejoin command, or must
// keep reading it as the pre-approval wait. Wrong one way, a device whose
// certificate lapsed while it was offline restarts into 401s with no next
// step. Wrong the other way, an invite device waiting for approval is told
// to fetch a credential it was never given. So the record decides, not a
// guess:
//
//   - a NAMED network joins by credential only (its --network value is a
//     credential or a bare re-entry), so its saved configuration — which
//     carries no marker — is a credential record by construction;
//   - the default network has two ways in, and its saved configuration
//     says which: the credential marker or, for a file written before the
//     raw string was scrubbed, the credential itself. Anything else (an
//     invite, or nothing recorded) is not a credential record.
func joinedByCredentialRecord(network, savedEntry string) bool {
	if network != "" && network != defaultNetworkName {
		return true
	}
	return savedEntry == credentialMarker || looksLikeCredential(savedEntry)
}

// runJoinNetworkGroup is ONE network's member lifecycle inside the shared
// process: entry (credential enrollment or saved-configuration re-entry),
// discovery client, view reporting, and the graceful leave. It returns only
// when the context ends — a member is resident — or with an entry failure.
//
// notifyAnnounceVerdict / allAnnounceVerdicts are the shared-process
// announcement ledger (see runJoinMultiNetwork): this network reports its
// announce loop's first verdict through the callback, and a re-entry with
// no credential holds its renewal-off warning behind ALL networks' first
// verdicts so it can never overtake a sibling's not-member hint.
func runJoinNetworkGroup(ctx context.Context, root string, spec joinNetworkSpec, pass string, opts joinAnnounceOpts, noExec bool, updateAck bool, updateSource string, notifyAnnounceVerdict func(), allAnnounceVerdicts <-chan struct{}) error {
	label := spec.Name
	if label == "" {
		label = defaultNetworkName
	}
	dir, err := resolveNetworkDir(root, spec.Name)
	if err != nil {
		return err
	}
	unlock, err := lockNetworkDir(dir)
	if err != nil {
		return err
	}
	defer unlock()

	// The pull direction's root for THIS network: the same default the
	// single-network join uses (<state>/share). Stage one has no per-group
	// --share-root override — a trunked group still serves pulls from its
	// own share directory, because a relayed get is served by the same
	// dispatch as a direct one (M5-27; the trunk's ListenerConfig must
	// carry the root or receiveGet refuses every relayed pull).
	getShareRoot := filepath.Join(dir, "share")

	var inv discovery.Invite
	var dev *identity.Device
	var credJoined *credential.Credential
	// savedEntry is the saved configuration's record of HOW this device
	// joined (the credential marker, or an invite). A re-entry writes the
	// configuration back, and it used to write it back WITHOUT that record:
	// the first restart of a default-network member erased the marker, and
	// the next one could no longer tell a credential device from an
	// invite device (joinedByCredentialRecord needs exactly that).
	var savedEntry string
	if spec.hasEntry() {
		credStr, err := resolveCredentialFrom(spec.Cred, spec.CredFile, false)
		if err != nil {
			return fmt.Errorf("network %s: %w", label, err)
		}
		cred, err := credential.Decode(credStr)
		if err != nil {
			return fmt.Errorf("network %s: bad credential: %w", label, err)
		}
		// Self-check for a friendly error; the node's check is the real one.
		if err := cred.Verify(cred.Public.AccountPub, time.Now().UTC()); err != nil {
			return fmt.Errorf("network %s: credential rejected: %w", label, err)
		}
		dev, err = ensureDeviceIdentity(dir, pass)
		if err != nil {
			return fmt.Errorf("network %s: %w", label, err)
		}
		if err := refuseSharedIdentity(root, dir, label, pass, dev.ID()); err != nil {
			return err
		}
		if dev.ID() == cred.Public.AccountID {
			return fmt.Errorf("network %s: this device's ID equals the account ID; a credential introduces a device, it does not make one an account", label)
		}
		ectx, cancel := context.WithTimeout(ctx, enrollTimeout)
		err = enrollWithCredentialUsing(ectx, cred, dev, enrollTransport())
		cancel()
		if err != nil {
			return fmt.Errorf("network %s: %w", label, err)
		}
		fmt.Fprintf(os.Stderr, "[%s] enrolled as device %s\n", label, dev.ID())
		inv = inviteFromCredential(cred)
		credJoined = cred
		// Record HOW this network was entered, the same mark the legacy
		// join writes: without it the saved configuration carries an empty
		// invite, and the first bare re-entry of a default network joined
		// as `--network default=<credential>` loses the credential record —
		// joinedByCredentialRecord then answers false, and a member back
		// from an outage longer than its certificate sits in silent 401s
		// instead of the rejoin command. Writing it for a named network is
		// harmless: named networks are credential records by construction
		// (joinedByCredentialRecord answers true before it reads this).
		savedEntry = credentialMarker
	} else {
		// Re-enter from the saved configuration: the identity and the
		// account/anchor record the FIRST join left behind.
		devPath := identity.IdentityPath(dir, identity.DeviceFileName)
		if _, err := os.Stat(devPath); err != nil {
			return fmt.Errorf("network %s: %s not found; re-entering a network needs the device identity that joined it — join with --network %s=<credential> instead", label, devPath, label)
		}
		dev, err = identity.LoadDevice(devPath, pass)
		if err != nil {
			return fmt.Errorf("network %s: %w", label, err)
		}
		if err := refuseSharedIdentity(root, dir, label, pass, dev.ID()); err != nil {
			return err
		}
		cfgPath := filepath.Join(dir, "discovery.json")
		blob, err := os.ReadFile(cfgPath)
		if err != nil {
			return fmt.Errorf("network %s: %s not found; this network has no saved join configuration — join it with a credential first", label, cfgPath)
		}
		var cfg discoveryConfig
		if err := json.Unmarshal(blob, &cfg); err != nil {
			return fmt.Errorf("network %s: %s is not a valid discovery config: %w", label, cfgPath, err)
		}
		inv, err = cfg.invite()
		if err != nil {
			return fmt.Errorf("network %s: saved join configuration is unusable: %w", label, err)
		}
		savedEntry = cfg.Invite
		// A bare restart must not relax the policy saved for this network.
		noExec = noExec || cfg.NoExec
		if spec.TrunkEndpoint == "" && (cfg.TrunkEndpoint != "" || cfg.TrunkID != "") {
			if err := validateNetworkTrunk(cfg.TrunkEndpoint, cfg.TrunkID); err != nil {
				return fmt.Errorf("network %s: invalid saved trunk: %w", label, err)
			}
			spec.TrunkEndpoint, spec.TrunkID = cfg.TrunkEndpoint, cfg.TrunkID
		}
		// A default-network re-entry whose record is EMPTY is the shape an
		// older version left behind: its first restart wrote the
		// configuration back without the credential marker, and without
		// that record this device can neither renew (the loop never
		// starts) nor be told why (the 401 reads as a pre-approval wait).
		// Say so once, at start-up, while the operator still holds the
		// identity and the credential — the fix is the one rejoin command.
		// Named networks are credential records by construction and
		// invite devices carry a non-empty invite; neither reaches this.
		if label == defaultNetworkName && savedEntry == "" {
			fmt.Fprintf(os.Stderr, "[%s] WARNING: the saved configuration does not record how this device joined — an older version erased that record on its first restart. Certificate renewal is disabled and the certificate will run to expiry (the anchor will then answer 401 with no further hint). Renewal comes back after ONE re-entry with the credential:\n  %s\n", label, rejoinCommand)
		}
	}

	// No direct listener: incoming transfers require this network's trunk.
	resolver := &liveViewResolver{accountPub: []byte(inv.AccountPub)}
	cl, err := discovery.NewClient(withDiscoveryClientTransport(discovery.ClientConfig{
		Addrs:                 inv.DiscoveryAddrs,
		Device:                dev,
		AccountID:             inv.AccountID,
		AccountPub:            []byte(inv.AccountPub),
		Endpoints:             nil,
		DisplayName:           opts.DisplayName,
		Geo:                   opts.Geo,
		Env:                   discovery.CollectEnvReport(Version),
		AllowLocalDiscovery:   discoveryAllowLocal(),
		AllowPrivateDiscovery: discoveryAllowPrivate(),
		Logger:                setupLogging(false),
		JoinedBefore:          joinedByCredentialRecord(spec.Name, savedEntry),
		OnAnnounceVerdict:     notifyAnnounceVerdict,
	}))
	if err != nil {
		return fmt.Errorf("network %s: %w", label, err)
	}
	// Pointed at the client UNCONDITIONALLY, for the same reason the
	// single-network join does it: a pure-outbound member's resolver must
	// still see the live view, or no membership lookup ever succeeds.
	resolver.set(cl)

	// Persisted only after every check passed (review F9): a failed join
	// must not leave a config file that looks approved.
	if _, err := saveDiscoveryConfig(dir, discoveryConfig{
		Invite:         savedEntry,
		AccountID:      string(inv.AccountID),
		AccountPub:     inv.AccountPub,
		DiscoveryAddrs: inv.DiscoveryAddrs,
		Endpoints:      nil,
		TrunkEndpoint:  spec.TrunkEndpoint,
		TrunkID:        spec.TrunkID,
		NoExec:         noExec,
		SavedAt:        time.Now(),
	}); err != nil {
		return fmt.Errorf("network %s: %w", label, err)
	}

	fmt.Fprintf(os.Stderr, "[%s] joining account %s via %s\n", label, inv.AccountID, strings.Join(inv.DiscoveryAddrs, ", "))
	fmt.Fprintf(os.Stderr, "[%s]   device   %s\n", label, dev.ID())

	// The client's lifetime is NOT the process context: the graceful
	// departure must run BEFORE the run loop is torn down (same shape as
	// the single-network join).
	runCtx, stopRun := context.WithCancel(ctx)
	var trunk memberTrunk
	defer trunk.stopAndWait(stopRun)
	go func() { _ = cl.Run(runCtx) }()
	// The loop starts on a re-entry WITHOUT a credential too, when this
	// network's record says it joined by one: the saved state keeps the
	// device, but nothing renews its certificate, and the loop's nil branch
	// is where the operator hears that (D-1). The record decides — not the
	// credential alone — because an invite device never had one, and the
	// loop has never run for it.
	//
	// The nil-credential branch's warning waits for EVERY network's first
	// announce verdict (allAnnounceVerdicts) instead of printing the moment
	// the goroutine starts. The warning ends in the same rejoin command the
	// anchor's not-member hint hands over, and a lapsed sibling's hint is
	// the line that says WHY — dropped first, the warning would fill the
	// operator's screen with the command alone and bury the hint it came
	// from. A network with a credential starts the loop immediately: its
	// first beat is an expiry check, and holding that behind a verdict
	// would only delay it.
	if credJoined != nil {
		go certRenewLoop(runCtx, credJoined, dev, enrollTransport())
	} else if joinedByCredentialRecord(label, savedEntry) {
		go func() {
			select {
			case <-allAnnounceVerdicts:
			case <-runCtx.Done():
				return
			}
			certRenewLoop(runCtx, nil, dev, enrollTransport())
		}()
	}

	gracefulLeave := func() {
		leaveCtx, cancelLeave := context.WithTimeout(context.Background(), gracefulLeaveTimeout)
		err := cl.Leave(leaveCtx)
		cancelLeave()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%sleave broadcast failed (%v); leaving through the connection close\n", networkViewPrefix(label), err)
		} else {
			fmt.Fprintf(os.Stderr, "%sleft the network (LEAVE broadcast sent)\n", networkViewPrefix(label))
		}
		stopRun()
	}

	// Stage-one joins are credential or re-entry joins: the roster decision
	// already happened, so there is no approval deadline here. A membership
	// that is LOST mid-run is reported honestly and the announce keeps
	// retrying — if the operator re-adds the device, the view returns.
	approvedAt := time.Time{}
	lastSig := ""
	for {
		select {
		case <-cl.Updates():
			if cl.Joined() {
				if spec.TrunkEndpoint != "" && trunk.done == nil && ctx.Err() == nil {
					fmt.Fprintf(os.Stderr, "[%s]   trunk    %s (device %s)\n", label, spec.TrunkEndpoint, spec.TrunkID)
					trunk.start(runCtx, dev, resolver, identity.DeviceID(spec.TrunkID), spec.TrunkEndpoint, filepath.Join(dir, "inbox"), noExec, getShareRoot, updateAck, updateSource, root)
				}
				if approvedAt.IsZero() {
					approvedAt = time.Now()
					updateConfirmPending(root)
					fmt.Fprintf(os.Stderr, "%sin the network: this device is a member\n", networkViewPrefix(label))
					printNetworkSnapshot(cl, dev, label)
					lastSig = networkViewSig(cl)
					continue
				}
				if sig := networkViewSig(cl); sig != lastSig {
					printNetworkSnapshot(cl, dev, label)
					lastSig = sig
				}
			} else if !approvedAt.IsZero() {
				fmt.Fprintf(os.Stderr, "%smembership lost: this device is no longer in the member list\n", networkViewPrefix(label))
				approvedAt = time.Time{}
			}
		case <-ctx.Done():
			if cl.Joined() {
				gracefulLeave()
			}
			return nil
		}
	}
}

// rejectMultiNetworkServingFlags refuses the serving flags on a join that
// runs the multi-network orchestration. Stage one is pure outbound: the
// flags below all describe inbound reachability, and pretending to accept
// them while serving nothing would be a lie the operator finds out about
// from a peer's side. Every refusal carries the escape hatch: the flags
// are the ONLY thing standing between a re-entering operator and the same
// join working again (field report: group post 696 §3).
func rejectMultiNetworkServingFlags(listen, endpoints int, relayTrunk, once bool) error {
	const hint = "\n  re-entering an existing network? drop these flags and run the same join again — stage one re-enters without them"
	if listen > 0 {
		return errors.New(
			"stage one of the multi-network join is OUTBOUND only: several networks in one process cannot bind --listen " +
				"(inbound links need per-handshake certificate routing — stage two); " +
				"run the network that needs inbound links as its own join process" + hint)
	}
	if endpoints > 0 {
		return errors.New(
			"--endpoint announces a listener's address; a multi-network join has no listener, so there is nothing to announce" + hint)
	}
	if relayTrunk {
		return errors.New(
			"--relay-trunk is ambiguous: specify one trunk per network with --network-trunk <name>=<host:port>,<trunk-device-id>" + hint)
	}
	if once {
		return errors.New(
			"--once ends the process at the first approval; several networks have no single approval to wait for — drop --once" + hint)
	}
	return nil
}

// multiNetworkFlagValue is the repeatable --network flag. Each occurrence is
// one network spec; values are never split on commas (a credential can
// contain any base64 character).
type multiNetworkFlagValue []string

func (f *multiNetworkFlagValue) String() string { return strings.Join(*f, " ") }

func (f *multiNetworkFlagValue) Set(v string) error {
	*f = append(*f, v)
	return nil
}
