// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/mesh"
)

// statusMember is the stable, read-only status contract. It deliberately
// mirrors the facts the discovery snapshot carries; runtime metrics belong to
// doctor or a future telemetry API and must not be invented here.
const (
	reachabilityDirect    = "direct"
	reachabilityRelayOnly = "relay-only"
	reachabilityUnknown   = "unknown"
	reachabilityDegraded  = "degraded"

	// ★ THE DEFAULT SNAPSHOT BUDGET. ★
	//
	// It used to be 800 ms, and that was too tight: the snapshot
	// arrives on the discovery node's push, so a machine that has just
	// come up — or a busy one — can miss the first push and then the
	// command reports "no member view within 800ms" for a network that
	// is perfectly fine.
	//
	// Measured by two independent testers on v1.0.0-rc3, from different
	// machines: `status --probe` failed on the first run and succeeded
	// on the second, with the same command.
	//
	// ⇒ 5 s is the budget. It is a WALL-CLOCK number, so it is not a
	// ⇒ correctness property and nothing asserts it — but it must be
	// ⇒ long enough that a healthy machine does not trip over it, and
	// ⇒ short enough that an unreachable node still fails fast. The
	// ⇒ operator can raise or lower it with --timeout.
	defaultStatusSnapshotTimeout = 5 * time.Second
)

// statusMember is the stable, read-only status contract. Reachability is
// deliberately conservative: discovery proves membership, liveness, and
// advertised candidates, but it does not prove that a peer can be dialled or
// that a relay data path is available. Those cases remain unknown until a
// transport probe supplies evidence.
type statusMember struct {
	DeviceID     identity.DeviceID `json:"device_id"`
	Online       bool              `json:"online"`
	Reachability string            `json:"reachability"`
	Endpoints    []string          `json:"endpoints"`
	LastSeen     string            `json:"last_seen,omitempty"`
	ProbeError   string            `json:"probe_error,omitempty"`
}

type statusReport struct {
	AccountID     identity.DeviceID `json:"account_id"`
	Version       uint64            `json:"version"`
	GeneratedAt   time.Time         `json:"generated_at"`
	Members       []statusMember    `json:"members"`
	Online        int               `json:"online"`
	CurrentDevice identity.DeviceID `json:"current_device_id"`
}

// networkStatusReport is one network's slice of the multi-network status
// document. The embedded report carries the SAME fields the single-network
// report always had — a multi-homing machine's JSON wraps them per network
// (the shape the panel consumes in stage two) instead of inventing a second
// member-row format.
type networkStatusReport struct {
	statusReport
	Network string `json:"network"`
	// Error carries why THIS network's view could not be gathered. A
	// network whose anchor is down is a status fact about that network,
	// not a reason to hide the others; the command exits non-zero only
	// when NO network could be reported.
	Error string `json:"error,omitempty"`
}

// statusMultiDocument is the --json shape for a state root that holds
// several networks (or that uses the groups/ layout at all — the shape is
// decided by the LAYOUT, so a consumer's parser depends on the machine, not
// on how many networks happen to be joined today).
type statusMultiDocument struct {
	Networks []networkStatusReport `json:"networks"`
}

// statusGatherOptions carries the knobs of one per-network collection pass.
type statusGatherOptions struct {
	// Pass is the --device-passphrase value for the per-network device files.
	Pass string
	// Timeout is the per-network budget for a verified discovery snapshot.
	Timeout time.Duration
	// ProbeID, when valid, runs an authenticated transport probe against
	// that member inside the network whose view holds it.
	ProbeID      identity.DeviceID
	ProbeTimeout time.Duration
	// SingleNetwork keeps the old single-network contract: the first
	// failure ends the pass and comes back as the raw error. The
	// multi-network shape records the failure on that network's own report
	// and goes on (a network whose anchor is down is a status fact about
	// that network, not a reason to hide the others).
	SingleNetwork bool
}

// gatherStatusReports opens one discovery session per network and returns
// the per-network reports, whether a probe found its target, and the first
// error a network reported.
//
// It is the ONE collector behind every surface that shows per-network
// state: `cmesh status` renders it on the terminal, `cmesh overview`
// renders it as a local web page. Same source, so the two can never
// disagree about what this machine's networks look like. Views are never
// merged across networks — each account's snapshot is verified on its own;
// merging would be the end of the anti-spoofing model.
func gatherStatusReports(nets []stateNetwork, opts statusGatherOptions) ([]networkStatusReport, bool, error) {
	reports := make([]networkStatusReport, 0, len(nets))
	probeBudget := time.Duration(0)
	if opts.ProbeID.Valid() {
		probeBudget = opts.ProbeTimeout
	}
	var firstErr error
	probeReported := false
	for _, n := range nets {
		rep := networkStatusReport{Network: n.Name}
		sessCtx, sessCancel := context.WithTimeout(context.Background(), opts.Timeout+probeBudget)
		snapshotCtx, snapshotCancel := context.WithTimeout(sessCtx, opts.Timeout)
		sess, err := openMeshSessionWithSnapshotTimeout(snapshotCtx, n.Dir, opts.Pass, nil, opts.Timeout)
		snapshotCancel()
		if err != nil {
			sessCancel()
			if opts.SingleNetwork {
				return nil, probeReported, err
			}
			rep.Error = err.Error()
			reports = append(reports, rep)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		snap := sess.cl.Snapshot()
		if snap == nil {
			sessCancel()
			err := errors.New("discovery returned no verified member view")
			if opts.SingleNetwork {
				return nil, probeReported, err
			}
			rep.Error = err.Error()
			reports = append(reports, rep)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		rep.AccountID = snap.AccountID
		rep.Version = snap.Version
		rep.GeneratedAt = snapVersionTime(snap)
		rep.CurrentDevice = sess.dev.ID()
		ids := make([]identity.DeviceID, 0, len(snap.Members))
		for id := range snap.Members {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		rep.Members = make([]statusMember, 0, len(ids))
		for _, id := range ids {
			mv := snap.Members[id]
			row := statusMember{
				DeviceID:     id,
				Online:       mv.Online,
				Reachability: statusReachability(mv),
				Endpoints:    append([]string(nil), mv.Endpoints...),
			}
			if !mv.LastSeen.IsZero() {
				row.LastSeen = mv.LastSeen.UTC().Format(time.RFC3339)
			}
			if mv.Online {
				rep.Online++
			}
			if id == opts.ProbeID {
				// The probe runs in the network whose view holds the
				// target: one machine holds one identity per network, so
				// the device is dialed with the identity that network
				// knows.
				probeCtx, probeCancel := context.WithTimeout(sessCtx, opts.ProbeTimeout)
				row.Reachability, row.ProbeError = probeMember(probeCtx, sess, id)
				probeCancel()
				probeReported = true
			}
			rep.Members = append(rep.Members, row)
		}
		reports = append(reports, rep)
		sessCancel()
	}
	return reports, probeReported, firstErr
}

// runStatus prints the last verified membership view. It is intentionally a
// snapshot command: it does not announce, mutate the roster, or create a
// second liveness writer. That keeps `mesh ping` and status observational.
//
// A state root can hold SEVERAL networks (M5-16 stage one: one machine,
// one process, one identity per network). Without --network every network
// is reported; the old single-network layout keeps the flat report it has
// always printed.
func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("device-passphrase", "", "passphrase for the device file (for scripting)")
	asJSON := fs.Bool("json", false, "emit structured JSON")
	network := fs.String("network", "", "restrict the report to one network (a state root can hold several; without it, every network it holds is reported)")
	timeout := fs.Duration("timeout", defaultStatusSnapshotTimeout, "budget for the verified discovery snapshot")
	probe := fs.String("probe", "", "probe one member with an authenticated direct QUIC ping")
	probeTimeout := fs.Duration("probe-timeout", 3*time.Second, "budget for the optional transport probe")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	var probeID identity.DeviceID
	if strings.TrimSpace(*probe) != "" {
		probeID = identity.DeviceID(strings.TrimSpace(*probe))
		if !probeID.Valid() {
			return ExitError{Code: 2, Err: fmt.Errorf("%q is not a valid probe device ID", *probe)}
		}
		if *probeTimeout <= 0 {
			return ExitError{Code: 2, Err: errors.New("status --probe-timeout must be positive")}
		}
	}

	root, err := stateDir(*state)
	if err != nil {
		return ExitError{Code: 2, Err: err}
	}
	// Which networks to report: the named one, or every one this state root
	// holds. A name that has never joined keeps the message that names the
	// missing file — the anchor/member distinction included.
	var nets []stateNetwork
	if trimmed := strings.TrimSpace(*network); trimmed != "" {
		dir, derr := stateNetworkDir(*state, trimmed)
		if derr != nil {
			return ExitError{Code: 2, Err: derr}
		}
		if _, serr := os.Stat(filepath.Join(dir, "discovery.json")); serr != nil {
			return ExitError{Code: 1, Err: errors.New(statusDiscoveryConfigError(dir))}
		}
		nets = []stateNetwork{{Name: trimmed, Dir: dir}}
	} else {
		nets, err = enumerateStateNetworks(root)
		if err != nil {
			return ExitError{Code: 1, Err: err}
		}
		if len(nets) == 0 {
			return ExitError{Code: 1, Err: errors.New(statusDiscoveryConfigError(root))}
		}
	}
	multi := hasNetworkLayout(root)

	// Each network opens and closes its own discovery session — views are
	// never merged across networks (each account's snapshot is verified on
	// its own; merging would be the end of the anti-spoofing model). The
	// collector is shared with `cmesh overview`, so the CLI report and the
	// local web page show the same per-network facts by construction.
	reports, probeReported, firstErr := gatherStatusReports(nets, statusGatherOptions{
		Pass:          *pass,
		Timeout:       *timeout,
		ProbeID:       probeID,
		ProbeTimeout:  *probeTimeout,
		SingleNetwork: !multi,
	})
	// The single-network path fails the command, exactly as it always has;
	// the collector hands back the raw error for that contract.
	if !multi && firstErr != nil {
		return ExitError{Code: 1, Err: fmt.Errorf("status: %w", firstErr)}
	}
	if probeID.Valid() && !probeReported {
		return ExitError{Code: 1, Err: fmt.Errorf("status --probe: %s is not a member of this network", probeID)}
	}
	// A multi-network report that got NO network at all is a failed
	// command; a partial one says so per network and still reports the
	// networks it reached.
	if multi && len(reports) > 0 {
		anyOK := false
		for _, r := range reports {
			if r.Error == "" {
				anyOK = true
			}
		}
		if !anyOK {
			return ExitError{Code: 1, Err: fmt.Errorf("status: %w", firstErr)}
		}
	}

	if *asJSON {
		var blob []byte
		var err error
		if multi {
			blob, err = json.MarshalIndent(statusMultiDocument{Networks: reports}, "", "  ")
		} else {
			blob, err = json.MarshalIndent(reports[0].statusReport, "", "  ")
		}
		if err != nil {
			return ExitError{Code: 1, Err: err}
		}
		fmt.Fprintln(os.Stdout, string(blob))
		return nil
	}

	if multi {
		for _, rep := range reports {
			if rep.Error != "" {
				fmt.Fprintf(os.Stdout, "network %s: error: %s\n", rep.Network, rep.Error)
				continue
			}
			fmt.Fprintf(os.Stdout, "network %s  account: %s  view: v%d  online: %d/%d\n",
				rep.Network, rep.AccountID, rep.Version, rep.Online, len(rep.Members))
			for _, row := range rep.Members {
				fmt.Fprintf(os.Stdout, "  %-16s %-7s%s\n", row.DeviceID, memberStateText(row), memberExtraText(row))
			}
		}
		return nil
	}

	report := reports[0]
	fmt.Fprintf(os.Stdout, "account: %s  view: v%d  online: %d/%d\n", report.AccountID, report.Version, report.Online, len(report.Members))
	for _, row := range report.Members {
		fmt.Fprintf(os.Stdout, "  %-16s %-7s%s\n", row.DeviceID, memberStateText(row), memberExtraText(row))
	}
	return nil
}

// memberStateText renders the online/offline column.
func memberStateText(row statusMember) string {
	if row.Online {
		return "online"
	}
	return "offline"
}

// memberExtraText renders the reachability/endpoints/last_seen/probe
// annotations of one member row.
func memberExtraText(row statusMember) string {
	extra := ""
	if len(row.Endpoints) > 0 {
		extra = " reachability=" + row.Reachability + " endpoints=" + strings.Join(row.Endpoints, ",")
	} else {
		extra = " reachability=" + row.Reachability
	}
	if row.LastSeen != "" {
		extra += " last_seen=" + row.LastSeen
	}
	if row.ProbeError != "" {
		extra += " probe_error=" + row.ProbeError
	}
	return extra
}

func probeMember(ctx context.Context, sess *meshSession, target identity.DeviceID) (string, string) {
	eps, err := sess.resolveTarget(ctx, target)
	if err != nil {
		return reachabilityDegraded, err.Error()
	}
	// The picker is used here too, so a probe of a pure-outbound member
	// succeeds THROUGH the trunk instead of reporting "degraded".
	link, used, err := mesh.DialViaPickerPath(ctx, mesh.DialConfig{
		Device:    sess.dev,
		Resolver:  sess.resolver,
		Target:    target,
		Endpoints: eps,
		Kind:      mesh.KindPing,
		Picker:    sess.picker(),
	})
	if err != nil {
		return reachabilityDegraded, err.Error()
	}
	defer link.Close()
	stats, err := mesh.PingExchangeStats(ctx, link, 1, 0)
	if err != nil || stats.Received != 1 {
		if err == nil {
			err = errors.New("probe received no reply")
		}
		return reachabilityDegraded, err.Error()
	}
	if used.Kind == mesh.PathRelay {
		return "relay", ""
	}
	return reachabilityDirect, ""
}

// statusReachability reports only what the current discovery snapshot proves.
// An advertised endpoint is a candidate, not a successful direct path, and an
// online member does not imply that this process has a relay data session to
// it. Keeping these cases unknown avoids turning membership facts into
// invented transport telemetry.
func statusReachability(_ discovery.MemberView) string {
	return reachabilityUnknown
}

// MemberSnapshot does not carry a generation timestamp. Keep status honest by
// using the command observation time instead of pretending the discovery node
// supplied one.
func snapVersionTime(_ *discovery.MemberSnapshot) time.Time { return time.Now().UTC() }

// runDoctor is the operational capability report. probe owns its JSON schema
// and exit-code contract, so doctor delegates instead of creating a second,
// drifting implementation.
func runDoctor(args []string) error { return runProbe(args) }
