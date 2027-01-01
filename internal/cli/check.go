// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// cmesh check — the join-state pre-flight (M5-32).
//
// One command, one screen, one question: is THIS device's membership state
// healthy? Four sections, each with a verdict and a number:
//
//	state      the state directory and the device identity in it
//	credential the --cred-file facts and the saved-state renewal record
//	anchor     the discovery channel, dialed and timed, against the
//	           anchors the saved configuration names
//	trunk      the relay trunk, dialed on the relay ALPN — only when one
//	           is configured; otherwise the section says why it is skipped
//
// DIVISION OF LABOUR WITH THE SIBLING COMMANDS. `cmesh doctor` reports the
// MACHINE (TUN, capabilities, outbound reachability) and delegates to
// internal/probe; `cmesh status` reports the NETWORK (the last verified
// member view). check reports the JOIN STATE between those two: the files
// this device holds, the credential it re-enters with, and whether the
// two channels those files name answer. It reuses the collector status
// uses (openMeshSessionWithSnapshotTimeout) for the anchor and the relay
// dial the trunk join uses (mesh.DialRelaySession) for the trunk, so the
// three commands cannot disagree about what "reachable" means.
//
// Every failing probe carries a one-line next step. The probes' budgets
// default to checkDefaultProbeTimeout and are capped below the QUIC
// transport's own handshake ceiling, so the message the operator reads is
// THIS command's — the one with the next step — and never the transport's
// bare timeout.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

// The section verdicts. The exit code is their worst: 0 all green, 1 any
// warn, 2 any fail. skipped counts as neither — a section that does not
// apply says so and stays out of the verdict.
const (
	checkStatusOK      = "ok"
	checkStatusWarn    = "warn"
	checkStatusFail    = "fail"
	checkStatusSkipped = "skipped"
)

// checkDefaultProbeTimeout is the budget for the anchor and trunk probes —
// the same number status gives its verified snapshot
// (defaultStatusSnapshotTimeout): both commands wait for the SAME event,
// the anchor's first verified push, and two defaults for one event would
// only invite the question which one is right.
const checkDefaultProbeTimeout = 5 * time.Second

// checkProbeCeiling caps --timeout. The QUIC transport abandons a handshake
// at quicTransportHandshakeTimeout (15 s, internal/mesh/direct.go) and the
// relay dial's own budget (dialBudget, 30 s) is longer still — the ordering
// quicTransportHandshakeTimeout < quicHandshakeTimeout < dialBudget is
// pinned there. A probe budget at or above the transport's ceiling returns
// the TRANSPORT's failure ("timeout: no recent network activity"), which
// reads like an unreachable peer instead of a slow one. Keeping the probe's
// budget under that ceiling keeps the probe's own message — the one with
// the next step — the last word.
const checkProbeCeiling = 15 * time.Second

// checkCredWarnTTL is where a credential's remaining life stops being "fine"
// and becomes "rotate now": inside this window a lapsed renewal ends the
// membership before the next routine maintenance is likely to catch it.
const checkCredWarnTTL = 7 * 24 * time.Hour

// checkReport is the --json shape. Fixed keys; a fact that was not
// collected has NO key (omitempty), never a fabricated value — the same
// contract the panel's MemberEnv keeps, so a reader can tell "not
// collected" from "collected and empty". The skips list carries the reason
// every absent section was left out, because a skipped section is a fact
// about the audit, not silence about one.
type checkReport struct {
	State      checkStateSection       `json:"state"`
	Network    string                  `json:"network"`
	Credential *checkCredentialSection `json:"credential,omitempty"`
	Anchor     *checkAnchorSection     `json:"anchor,omitempty"`
	Trunk      *checkTrunkSection      `json:"trunk,omitempty"`
	Skips      []checkSkip             `json:"skips,omitempty"`
}

// checkSkip says why one section produced no facts at all.
type checkSkip struct {
	Section string `json:"section"`
	Reason  string `json:"reason"`
}

// checkStateSection is the state directory and the identity in it. Role
// says which kind of node the directory belongs to: an ANCHOR (it holds the
// account) has no join state to audit, and the join-shaped sections are
// skipped for it rather than failed — the anchor must never be told to
// join (Round 104).
type checkStateSection struct {
	Status        string `json:"status"`
	StateDir      string `json:"state_dir"`
	Role          string `json:"role,omitempty"` // "member" | "anchor"
	DeviceID      string `json:"device_id,omitempty"`
	CertFile      string `json:"cert_file,omitempty"`
	CertExpiresAt string `json:"cert_expires_at,omitempty"`
	// CertExpired is a pointer because false is a REPORTED fact, not an
	// absent one (the MemberEnv rule): a valid certificate must survive
	// omitempty.
	CertExpired *bool  `json:"cert_expired,omitempty"`
	Error       string `json:"error,omitempty"`
	Hint        string `json:"hint,omitempty"`
}

// checkCredentialSection carries the two independent credential facts: the
// --cred-file file (when one was named) and the saved configuration's
// renewal record. Either fact alone justifies the section's presence.
type checkCredentialSection struct {
	Status string `json:"status"`
	// CredFile names the file the facts below came from. Absent when no
	// --cred-file was given.
	CredFile string `json:"cred_file,omitempty"`
	// CredFileOK is a pointer for the same reason CertExpired is: a file
	// that exists must survive omitempty.
	CredFileOK    *bool  `json:"cred_file_ok,omitempty"`
	CredID        string `json:"cred_id,omitempty"`
	CredExpiresAt string `json:"cred_expires_at,omitempty"`
	// CredTTL is the remaining life in human units, display only.
	CredTTL string `json:"cred_ttl,omitempty"`
	// RenewalRecord is what the saved configuration records about HOW this
	// device joined: "credential" (renewal runs on a re-entry), "invite"
	// (no credential ever existed), or "none" — the erased-record face of
	// the D-1 defect, where a bare re-entry can neither renew nor be told
	// why. Absent when no saved configuration could be read.
	RenewalRecord string `json:"renewal_record,omitempty"`
	Error         string `json:"error,omitempty"`
	Hint          string `json:"hint,omitempty"`
}

// checkAnchorSection is the discovery channel: dialed through the same
// session open `cmesh status` uses. LatencyMs is when the anchor's first
// verified view arrived — a display number, never a claim.
type checkAnchorSection struct {
	Status    string   `json:"status"`
	Addrs     []string `json:"addrs,omitempty"`
	LatencyMs int64    `json:"latency_ms,omitempty"`
	Error     string   `json:"error,omitempty"`
	Hint      string   `json:"hint,omitempty"`
}

// checkTrunkSection is the relay trunk, dialed on the relay ALPN exactly as
// the trunk join dials it. Present when the saved configuration carries a
// trunk; the section itself says "skipped" when it is configured but could
// not be probed.
type checkTrunkSection struct {
	Status    string `json:"status"`
	Endpoint  string `json:"endpoint,omitempty"`
	TrunkID   string `json:"trunk_id,omitempty"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
	Hint      string `json:"hint,omitempty"`
}

// checkInputs is what one audit runs with, resolved once by runCheck.
type checkInputs struct {
	Dir      string
	Network  string // the --network flag value; "" is the default network
	Label    string // the display name of the network ("" resolved to "default")
	Pass     string
	CredFile string
	Budget   time.Duration
}

// runCheck implements `cmesh check`.
func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	network := fs.String("network", "", "which network to check when this state directory holds several (default: the root itself)")
	pass := fs.String("device-passphrase", "", "passphrase for the device file (for scripting)")
	credFile := fs.String("cred-file", "", "a team credential FILE to check (existence, parse, remaining TTL) — the file the rejoin command names")
	timeout := fs.Duration("timeout", checkDefaultProbeTimeout, "budget for the anchor and trunk probes (stays under the transport's 15s handshake ceiling so the probe's own message wins)")
	asJSON := fs.Bool("json", false, "emit structured JSON (fixed keys; a fact not collected has no key)")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if *timeout <= 0 {
		return ExitError{Code: 2, Err: errors.New("check --timeout must be positive")}
	}
	if *timeout >= checkProbeCeiling {
		return ExitError{Code: 2, Err: fmt.Errorf(
			"check --timeout must stay under %s: the QUIC transport abandons a handshake at that ceiling, "+
				"so a longer budget returns the transport's timeout — which reads like an unreachable peer instead of a slow one",
			checkProbeCeiling)}
	}
	dir, err := stateNetworkDir(*state, *network)
	if err != nil {
		return ExitError{Code: 2, Err: err}
	}
	label := strings.TrimSpace(*network)
	if label == "" {
		label = defaultNetworkName
	}
	in := checkInputs{
		Dir:      dir,
		Network:  strings.TrimSpace(*network),
		Label:    label,
		Pass:     *pass,
		CredFile: *credFile,
		Budget:   *timeout,
	}
	// The passphrase is resolved once, and only when there is an identity
	// to unlock: a state directory that does not exist yet must not stop to
	// prompt for a passphrase nothing can use.
	if _, serr := os.Stat(identity.IdentityPath(in.Dir, identity.DeviceFileName)); serr == nil {
		in.Pass, err = readPassphrase(in.Pass, "device passphrase")
		if err != nil {
			return ExitError{Code: 1, Err: err}
		}
	}
	rep := gatherCheck(in)
	if *asJSON {
		blob, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return ExitError{Code: 2, Err: err}
		}
		fmt.Fprintln(os.Stdout, string(blob))
	} else {
		printCheckReport(os.Stdout, rep)
	}
	return ExitError{Code: checkExitCode(rep)}
}

// gatherCheck collects the four sections. The saved configuration is read
// ONCE — the renewal record and the trunk both live in it — and the anchor
// probe's session stays open so the trunk probe can pin the trunk's
// certificate against the same verified view, the way the trunk join pins
// against the join's own resolver.
func gatherCheck(in checkInputs) *checkReport {
	rep := &checkReport{State: checkStateSection{StateDir: in.Dir}, Network: in.Label}

	// --- section 1: the state directory and the identity.
	identityOK := checkGatherState(rep, in)

	// The saved configuration feeds the renewal record and the trunk. A
	// directory that does not exist has neither.
	cfg, cfgErr := readCheckConfig(in.Dir)

	// --- section 2: the credential. It needs no device identity, so it
	// runs even when the state section failed: a broken identity and a
	// broken credential are independent facts, and hiding one behind the
	// other would cost the operator a round trip.
	rep.Credential = gatherCheckCredential(in, cfg, cfgErr)

	// --- sections 3 and 4 need a working identity: the discovery session
	// and the trunk dial both present the device certificate. An anchor
	// has no join state to audit at all: it IS the network. Skipping —
	// not failing — is the Round-104 rule in section form. Each path
	// records exactly one reason per absent section.
	if !identityOK {
		rep.addSkip("anchor", "the device identity did not load (see the state section)")
		rep.addSkip("trunk", "the device identity did not load (see the state section)")
		if rep.Credential == nil {
			rep.addSkip("credential",
				"no --cred-file was given and no saved join configuration was readable, so there is no credential fact to report")
		}
		return rep
	}
	if rep.State.Role == "anchor" {
		reason := "this state directory is an ANCHOR's (it holds account.json): it has no join state; inspect it with cmesh cred list and cmesh account show"
		rep.addSkip("credential", reason)
		rep.addSkip("anchor", reason)
		rep.addSkip("trunk", reason)
		return rep
	}
	if rep.Credential == nil {
		rep.addSkip("credential",
			"no --cred-file was given and no saved join configuration was readable, so there is no credential fact to report")
	}

	// --- section 3: the anchor, through the collector status uses. The
	// session stays open under sessCtx so the trunk probe can pin the
	// trunk's certificate against the same verified view; the snapshot
	// itself gets the operator's budget, exactly as status gives it.
	sessCtx, cancel := context.WithTimeout(context.Background(), in.Budget+in.Budget)
	defer cancel()
	sess, addrs, latency, probeErr := probeCheckAnchor(sessCtx, in, cfg)
	anchor := &checkAnchorSection{Addrs: addrs, LatencyMs: latency.Milliseconds()}
	if probeErr != nil {
		anchor.Status = checkStatusFail
		anchor.Error = probeErr.Error()
		anchor.Hint = checkAnchorHint(probeErr, in.Dir)
	} else {
		anchor.Status = checkStatusOK
	}
	rep.Anchor = anchor

	// --- section 4: the trunk. Only a trunk the saved configuration
	// carries is probed; anything else is a skip with its reason.
	rep.Trunk = gatherCheckTrunk(in, cfg, cfgErr, sess, sessCtx, probeErr == nil)
	if rep.Trunk == nil {
		if cfgErr != nil {
			rep.addSkip("trunk", "the saved join configuration was not readable, so no trunk was collected")
		} else {
			rep.addSkip("trunk", "no trunk configured — this member has no relay trunk; join with --network-trunk <name>=<endpoint>,<trunk-device-id> to become reachable for relayed sessions")
		}
	}
	return rep
}

// checkGatherState fills the state section and reports whether the device
// identity loaded. The identity file IS the certificate subject here: the
// device ID is derived from the key, so a device that decrypts and parses
// has, by construction, a parseable certificate identity. A local
// certificate FILE (<deviceID>.cert.json, what `account device-add`
// writes) is parsed when present.
func checkGatherState(rep *checkReport, in checkInputs) bool {
	st := &rep.State
	if _, err := os.Stat(in.Dir); err != nil {
		st.Status = checkStatusFail
		st.Error = fmt.Sprintf("%s does not exist", in.Dir)
		st.Hint = "create the identity first: cmesh init --state <dir>"
		return false
	}
	if isAnchorState(in.Dir) {
		st.Role = "anchor"
	} else {
		st.Role = "member"
	}
	devPath := identity.IdentityPath(in.Dir, identity.DeviceFileName)
	dev, err := identity.LoadDevice(devPath, in.Pass)
	if err != nil {
		st.Status = checkStatusFail
		st.Error = err.Error()
		st.Hint = "the device file is encrypted: retry with --device-passphrase (or CMESH_PASSPHRASE), the same passphrase cmesh status takes"
		return false
	}
	st.Status = checkStatusOK
	st.DeviceID = string(dev.ID())

	// The local certificate file is optional — a credential-joined member
	// holds no copy, the anchor holds the live one — so its absence is not
	// a fact and leaves no key.
	certPath := identity.IdentityPath(in.Dir, string(dev.ID())+identity.CertSuffix)
	if _, err := os.Stat(certPath); err != nil {
		return true
	}
	cert, err := identity.LoadCert(certPath)
	if err != nil {
		// A file that exists but does not parse is a WARN, not a FAIL: the
		// live certificate is the anchor's, and this local copy is a
		// convenience the member process does not read.
		st.Status = checkStatusWarn
		st.CertFile = certPath
		st.Error = "local certificate does not parse: " + err.Error()
		st.Hint = "re-issue it with cmesh account device-add --state <dir>, or remove the file — the anchor holds the live certificate"
		return true
	}
	st.CertFile = certPath
	st.CertExpiresAt = cert.ExpiresAt.Local().Format(time.RFC3339)
	expired := cert.Expired(time.Now().UTC())
	st.CertExpired = &expired
	if expired {
		st.Status = checkStatusWarn
		st.Hint = "the local certificate has lapsed; renewal runs in the member process — one re-entry with the credential refreshes it:\n  " + rejoinCommand
	}
	return true
}

// readCheckConfig reads the saved join configuration. A missing file is an
// os.ErrNotExist error here — the ANCHOR/MEMBER wording for that shape is
// openMeshSessionWithSnapshotTimeout's (statusDiscoveryConfigError), and
// the anchor probe below produces it — while a file that exists but does
// not parse is this command's own finding: the renewal decision reads it.
func readCheckConfig(dir string) (discoveryConfig, error) {
	var cfg discoveryConfig
	path := filepath.Join(dir, "discovery.json")
	blob, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(blob, &cfg); err != nil {
		return cfg, fmt.Errorf("%s is not a valid discovery config: %w", path, err)
	}
	return cfg, nil
}

// gatherCheckCredential collects the credential facts. cfg/cfgErr carry the
// saved configuration; the --cred-file facts are independent of both.
// Returns nil when the section collected no fact at all.
func gatherCheckCredential(in checkInputs, cfg discoveryConfig, cfgErr error) *checkCredentialSection {
	sec := &checkCredentialSection{}
	raise := func(status string) {
		switch status {
		case checkStatusFail:
			sec.Status = checkStatusFail
		case checkStatusWarn:
			if sec.Status != checkStatusFail {
				sec.Status = checkStatusWarn
			}
		}
	}
	addDetail := func(errMsg, hint string) {
		if errMsg != "" {
			if sec.Error == "" {
				sec.Error = errMsg
			} else {
				sec.Error += "; " + errMsg
			}
		}
		if hint != "" {
			if sec.Hint == "" {
				sec.Hint = hint
			} else {
				sec.Hint += "\n" + hint
			}
		}
	}

	// --- the --cred-file facts.
	if in.CredFile != "" {
		sec.CredFile = in.CredFile
		blob, err := os.ReadFile(in.CredFile)
		if err != nil {
			sec.CredFileOK = ptrBool(false)
			raise(checkStatusFail)
			addDetail(fmt.Sprintf("credential file %s: %v", in.CredFile, err),
				"the file moved or was never written — re-create it with cmesh cred create --disc host:port, or ask the owner for the credential string")
		} else {
			sec.CredFileOK = ptrBool(true)
			cred, derr := credential.Decode(strings.TrimSpace(string(blob)))
			if derr != nil {
				raise(checkStatusFail)
				addDetail(fmt.Sprintf("credential file %s does not parse: %v", in.CredFile, derr),
					"the file is truncated or altered — fetch the credential again from the owner")
			} else {
				sec.CredID = cred.Public.ID
				sec.CredExpiresAt = cred.Public.ExpiresAt.Local().Format(time.RFC3339)
				ttl := cred.Public.ExpiresAt.Sub(time.Now().UTC())
				sec.CredTTL = checkHumanTTL(ttl)
				// The join's own self-check (runJoinNetworkGroup): the
				// anchor's verdict is the real one, this catches a lapsed
				// or altered credential before the next re-entry tries it.
				if verr := cred.Verify(cred.Public.AccountPub, time.Now().UTC()); verr != nil {
					raise(checkStatusFail)
					addDetail(fmt.Sprintf("credential %s rejected: %v", cred.Public.ID, verr),
						"membership ends when the certificate lapses — rejoin with a NEW credential (the same state directory keeps the device key):\n  "+rejoinCommand)
				} else if ttl < checkCredWarnTTL {
					raise(checkStatusWarn)
					addDetail("",
						"the credential is close to its expiry — ask the owner for a fresh one (cmesh cred create --disc host:port) and rejoin with it before it lapses:\n  "+rejoinCommand)
				}
			}
		}
	}

	// --- the saved-state renewal record.
	if cfgErr == nil {
		kind, status, hint := checkRenewalFace(in.Network, cfg.Invite)
		sec.RenewalRecord = kind
		raise(status)
		if status != checkStatusOK {
			addDetail("the saved configuration records no renewal path (record: none)", hint)
		}
		return finishCredentialSection(sec)
	}
	if !errors.Is(cfgErr, os.ErrNotExist) {
		// A config that exists but does not parse is a defect of the
		// credential record: the renewal decision reads this file.
		raise(checkStatusFail)
		addDetail(cfgErr.Error(),
			"rejoin with the credential to rewrite the saved configuration:\n  "+rejoinCommand)
	}
	// A MISSING saved configuration is not a credential fact — the anchor
	// probe reports that shape with the exact anchor/member wording.
	if sec.CredFile == "" {
		return nil
	}
	return finishCredentialSection(sec)
}

// finishCredentialSection gives a section that collected facts but found
// nothing wrong its green verdict: absence of a defect is the ok status,
// never an empty one.
func finishCredentialSection(sec *checkCredentialSection) *checkCredentialSection {
	if sec.Status == "" {
		sec.Status = checkStatusOK
	}
	return sec
}

// checkRenewalFace maps a saved join record to the renewal fact it carries.
//
// The truth table is joinedByCredentialRecord's, restated for display: a
// NAMED network is a credential record by construction (its --network
// value is a credential or a bare re-entry, whatever the file says); the
// DEFAULT network's marker (or a pre-scrub credential string) says the
// renewal loop runs on a re-entry; an invite string says a credential never
// existed; and an EMPTY record on the default network is the known defect
// face — an older build erased the marker on its first restart, so a bare
// re-entry can neither renew nor be told why. That face WARNs and hands
// over the rejoin command, exactly as the join's own start-up warning does.
func checkRenewalFace(network, saved string) (kind, status, hint string) {
	if network != "" && network != defaultNetworkName {
		return "credential", checkStatusOK, ""
	}
	if saved == "" {
		return "none", checkStatusWarn,
			"an older build erased the record of how this device joined: a bare re-entry has no certificate renewal " +
				"and the certificate runs to expiry (the anchor then answers 401 with no further hint). " +
				"Renewal comes back after ONE re-entry with the credential:\n  " + rejoinCommand
	}
	if joinedByCredentialRecord(network, saved) {
		return "credential", checkStatusOK, ""
	}
	return "invite", checkStatusOK, ""
}

// probeCheckAnchor opens the discovery session the way status does and
// returns how long the first verified view took. The session is returned
// open (it dies with ctx) so the trunk probe can pin against the same view.
func probeCheckAnchor(ctx context.Context, in checkInputs, cfg discoveryConfig) (*meshSession, []string, time.Duration, error) {
	start := time.Now()
	// The snapshot budget is the operator's --timeout; the session lives a
	// little longer so the trunk probe fits inside the same session.
	sess, err := openMeshSessionWithSnapshotTimeout(ctx, in.Dir, in.Pass, nil, in.Budget)
	latency := time.Since(start)
	addrs := append([]string(nil), cfg.DiscoveryAddrs...)
	if len(addrs) == 0 {
		addrs = []string{"(the saved invite's addresses)"}
	}
	return sess, addrs, latency, err
}

// checkAnchorHint is the next step for a failed anchor probe. The probe's
// errors already carry their own guidance where the collector produces it
// (the removed-from-network wording, the not-joined wording); the hint adds
// the one thing those messages cannot know — where the addresses came from.
func checkAnchorHint(err error, dir string) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "removed from this network"):
		return "if this is unexpected, the owner can re-add the device — rejoin with the SAME state directory once that happened:\n  " + rejoinCommand
	case strings.Contains(msg, "not found"):
		return "this device has no saved join configuration — join first (cmesh join), then check again"
	default:
		return "the discovery addresses come from " + filepath.Join(dir, "discovery.json") +
			" — verify the node is up and reachable; cmesh doctor rules out local network faults"
	}
}

// gatherCheckTrunk probes the saved trunk. A trunk the saved configuration
// carries is dialed on the relay ALPN exactly as the trunk join dials it
// (mesh.DialRelaySession), against the session's own verified view — the
// trunk's certificate is pinned the same way the real join pins it, so a
// green line here means the join will accept the trunk too. Returns nil
// when no trunk was collected (the skip list explains the section).
func gatherCheckTrunk(in checkInputs, cfg discoveryConfig, cfgErr error, sess *meshSession, parent context.Context, anchorOK bool) *checkTrunkSection {
	if cfgErr != nil {
		return nil
	}
	if cfg.TrunkEndpoint == "" && cfg.TrunkID == "" {
		return nil
	}
	sec := &checkTrunkSection{
		Endpoint: cfg.TrunkEndpoint,
		TrunkID:  cfg.TrunkID,
	}
	// The saved trunk is validated the way a re-entry validates it
	// (validateNetworkTrunk): a join never writes a half trunk, so a half
	// one on disk is corruption, and rejoining rewrites it.
	if cfg.TrunkEndpoint == "" || cfg.TrunkID == "" {
		sec.Status = checkStatusFail
		sec.Error = fmt.Sprintf("invalid saved trunk: endpoint %q, trunk ID %q — one of the two is missing", cfg.TrunkEndpoint, cfg.TrunkID)
		sec.Hint = "rejoin with --network-trunk <name>=<endpoint>,<trunk-device-id> to rewrite the saved trunk"
		return sec
	}
	if !anchorOK {
		sec.Status = checkStatusSkipped
		sec.Error = "not probed: the anchor probe failed, and the trunk's certificate is pinned against the verified member view it opens"
		sec.Hint = "fix the anchor section first, then check again"
		return sec
	}
	latency, err := dialCheckTrunk(parent, sess, cfg.TrunkEndpoint, cfg.TrunkID, in.Budget)
	sec.LatencyMs = latency.Milliseconds()
	if err != nil {
		sec.Status = checkStatusFail
		sec.Error = err.Error()
		sec.Hint = "the trunk endpoint must be the trunk's UDP address and the trunk ID its device ID — " +
			"rejoin with --network-trunk <name>=<endpoint>,<trunk-device-id> to rewrite the saved trunk"
		return sec
	}
	sec.Status = checkStatusOK
	return sec
}

// dialCheckTrunk makes ONE relay-protocol dial of the trunk and closes it.
//
// The budget is the operator's --timeout, and it must stay SHORTER than the
// dial the transport makes: mesh's dialRelayOne runs under its own dialBudget
// (30 s) with the transport's handshake ceiling at 15 s, so a probe budget
// under 15 s is what fires first — this function's error, wrapped with the
// section's hint, is what the operator reads. That ordering is the mirror
// of the lesson dialRelayOne pins (its budget must OUTLAST the handshake;
// a probe's must not).
func dialCheckTrunk(parent context.Context, sess *meshSession, endpoint, trunkID string, budget time.Duration) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	start := time.Now()
	link, err := mesh.DialRelaySession(ctx, sess.dev, sess.resolver, identity.DeviceID(trunkID), []string{endpoint})
	latency := time.Since(start)
	if err != nil {
		return latency, err
	}
	link.Close()
	return latency, nil
}

// checkExitCode is the verdict: 2 any fail, else 1 any warn, else 0.
// skipped weighs nothing.
func checkExitCode(rep *checkReport) int {
	worst := 0
	raise := func(status string) {
		switch status {
		case checkStatusFail:
			worst = 2
		case checkStatusWarn:
			if worst < 1 {
				worst = 1
			}
		}
	}
	raise(rep.State.Status)
	if rep.Credential != nil {
		raise(rep.Credential.Status)
	}
	if rep.Anchor != nil {
		raise(rep.Anchor.Status)
	}
	if rep.Trunk != nil {
		raise(rep.Trunk.Status)
	}
	return worst
}

// addSkip records why a section produced no facts at all.
func (r *checkReport) addSkip(section, reason string) {
	r.Skips = append(r.Skips, checkSkip{Section: section, Reason: reason})
}

// checkSkipReason returns the recorded reason for a section, or "".
func (r *checkReport) checkSkipReason(section string) string {
	for _, s := range r.Skips {
		if s.Section == section {
			return s.Reason
		}
	}
	return ""
}

// checkMark is the per-section verdict glyph.
func checkMark(status string) string {
	switch status {
	case checkStatusOK:
		return "✓"
	case checkStatusWarn:
		return "⚠"
	case checkStatusFail:
		return "✗"
	default:
		return "−"
	}
}

// checkHumanTTL renders a remaining lifetime in human units, largest unit
// first. A non-positive duration is expired.
func checkHumanTTL(d time.Duration) string {
	if d <= 0 {
		return "expired"
	}
	if days := int(d / (24 * time.Hour)); days > 0 {
		return fmt.Sprintf("%dd%dh", days, int(d%(24*time.Hour)/time.Hour))
	}
	if h := int(d / time.Hour); h > 0 {
		return fmt.Sprintf("%dh%dm", h, int(d%time.Hour/time.Minute))
	}
	return fmt.Sprintf("%dm", int(d/time.Minute))
}

func ptrBool(v bool) *bool { return &v }

// printCheckReport renders the one-screen human report: every section gets
// a line, present or skipped — a screen that answers the question is the
// contract, so a section that collected nothing still says why.
func printCheckReport(w io.Writer, rep *checkReport) {
	fmt.Fprintf(w, "cmesh check — network %s (%s)\n", rep.Network, rep.State.StateDir)

	// --- state
	line := fmt.Sprintf("  %-10s %s state %s", "state", checkMark(rep.State.Status), rep.State.StateDir)
	switch {
	case rep.State.DeviceID != "":
		line += fmt.Sprintf(" — device %s (%s, identity parses)", rep.State.DeviceID, rep.State.Role)
	case rep.State.Role == "anchor":
		line += " — anchor state directory"
	}
	fmt.Fprintln(w, line)
	checkDetailLine(w, rep.State.Error)
	checkDetailLine(w, rep.State.Hint)

	// --- credential
	if rep.Credential != nil {
		c := rep.Credential
		fmt.Fprintf(w, "  %-10s %s credential\n", "credential", checkMark(c.Status))
		if c.RenewalRecord != "" {
			what := "saved renewal record: " + c.RenewalRecord
			switch c.RenewalRecord {
			case "credential":
				what += " (renewal runs on a re-entry)"
			case "invite":
				what += " (joined through an invite; no credential renewal)"
			case "none":
				what += " (empty — a bare re-entry cannot renew)"
			}
			fmt.Fprintf(w, "  %-10s %s\n", "", what)
		}
		if c.CredFile != "" {
			exists := "missing"
			if c.CredFileOK != nil && *c.CredFileOK {
				exists = "present"
			}
			facts := fmt.Sprintf("cred file %s: %s", c.CredFile, exists)
			if c.CredID != "" {
				facts += fmt.Sprintf(", id %s, %s left (expires %s)", c.CredID, c.CredTTL, c.CredExpiresAt)
			}
			fmt.Fprintf(w, "  %-10s %s\n", "", facts)
		}
		checkDetailLine(w, c.Error)
		checkDetailLine(w, c.Hint)
	} else {
		fmt.Fprintf(w, "  %-10s − credential — skipped: %s\n", "credential", rep.checkSkipReason("credential"))
	}

	// --- anchor
	if rep.Anchor != nil {
		a := rep.Anchor
		if a.Status == checkStatusOK {
			fmt.Fprintf(w, "  %-10s %s anchor %s — verified view in %dms\n",
				"anchor", checkMark(a.Status), strings.Join(a.Addrs, ", "), a.LatencyMs)
		} else {
			fmt.Fprintf(w, "  %-10s %s anchor %s\n", "anchor", checkMark(a.Status), strings.Join(a.Addrs, ", "))
		}
		checkDetailLine(w, a.Error)
		checkDetailLine(w, a.Hint)
	} else {
		fmt.Fprintf(w, "  %-10s − anchor — skipped: %s\n", "anchor", rep.checkSkipReason("anchor"))
	}

	// --- trunk
	if rep.Trunk != nil {
		t := rep.Trunk
		switch t.Status {
		case checkStatusOK:
			fmt.Fprintf(w, "  %-10s %s trunk %s (device %s) — relay dial in %dms\n",
				"trunk", checkMark(t.Status), t.Endpoint, t.TrunkID, t.LatencyMs)
		case checkStatusSkipped:
			fmt.Fprintf(w, "  %-10s − trunk %s (device %s) — skipped: %s\n",
				"trunk", t.Endpoint, t.TrunkID, t.Error)
		default:
			fmt.Fprintf(w, "  %-10s %s trunk %s (device %s)\n", "trunk", checkMark(t.Status), t.Endpoint, t.TrunkID)
		}
		checkDetailLine(w, t.Hint)
	} else {
		fmt.Fprintf(w, "  %-10s − trunk — skipped: %s\n", "trunk", rep.checkSkipReason("trunk"))
	}

	switch checkExitCode(rep) {
	case 0:
		fmt.Fprintln(w, "verdict: ok (exit 0)")
	case 1:
		fmt.Fprintln(w, "verdict: warn (exit 1)")
	default:
		fmt.Fprintln(w, "verdict: fail (exit 2)")
	}
}

// checkDetailLine prints a non-empty detail line under the section lines.
func checkDetailLine(w io.Writer, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		fmt.Fprintf(w, "  %-10s %s\n", "", l)
	}
}
