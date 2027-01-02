// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Package cli implements the command line interface.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/muzimu217/container-mesh/internal/version"
)

// Version is stamped at build time with -ldflags "-X ...cli.Version=...".
var Version = "dev"

// init hands the stamped version to the package that reports it.
//
// The @info verb runs in internal/mesh and prints the peer's version. That
// package cannot import this one — this one already imports it — so the
// value is passed over here, at startup. The alternative was printing the
// Go toolchain version in the "version" field, which told the operator
// nothing about the peer while looking like the product version.
func init() {
	version.Version = Version
}

// ExitError carries a specific process exit code.
type ExitError struct {
	Code int
	Err  error
}

func (e ExitError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit %d", e.Code)
	}
	return e.Err.Error()
}

func (e ExitError) Unwrap() error { return e.Err }

// Run dispatches a subcommand.
func Run(args []string) error {
	if len(args) == 0 {
		usage(os.Stderr)
		return ExitError{Code: 2, Err: errors.New("missing subcommand")}
	}

	switch args[0] {
	case "probe":
		return runProbe(args[1:])
	case "status":
		return runStatus(args[1:])
	case "overview":
		return runOverview(args[1:])
	case "doctor":
		return runDoctor(args[1:])
	case "check":
		return runCheck(args[1:])
	case "relay":
		return runRelay(args[1:])
	case "send":
		return runSend(args[1:])
	case "recv":
		return runRecv(args[1:])
	case "forward":
		return runForward(args[1:])
	case "init":
		return runInit(args[1:])
	case "account":
		return runAccount(args[1:])
	case "show-pub":
		return runShowPub(args[1:])
	case "invite":
		return runInvite(args[1:])
	case "join":
		return runJoin(args[1:])
	case "cred":
		return runCred(args[1:])
	case "team":
		return runTeam(args[1:])
	case "verify":
		return runVerify(args[1:])
	case "serve-discovery":
		return runServeDiscovery(args[1:])
	case "mesh":
		return runMesh(args[1:])
	case "dial":
		return runDial(args[1:])
	case "msg":
		return runMsg(args[1:])
	case "send-to":
		return runSendTo(args[1:])
	case "get":
		return runGet(args[1:])
	case "update":
		return runUpdate(args[1:])
	case "bench":
		return runBench(args[1:])
	case "run":
		return runRun(args[1:])
	case "exec":
		return runExec(args[1:])
	case "version", "-v", "--version":
		fmt.Printf("cmesh %s\n", Version)
		return nil
	case "help", "-h", "--help":
		usage(os.Stdout)
		return nil
	default:
		usage(os.Stderr)
		return ExitError{Code: 2, Err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `cmesh — userspace container-to-container messaging and file transfer

Usage:
  cmesh status [--state DIR] [--device-passphrase PASS] [--json]
        Show the last verified member view, including offline members,
        announced endpoints, last_seen and the roster version. Use
        --probe DEVICE_ID for one explicit authenticated direct QUIC probe;
        without it reachability remains unknown unless a future relay session
        supplies evidence. A state directory that holds several networks
        (one identity per network, see cmesh join --network) reports each
        network separately; --network NAME restricts the report to one.

  cmesh overview [--state DIR] [--addr 127.0.0.1:7899] [--timeout 5s]
        Serve a small local web page with the same per-network facts
        status prints: one card per network this machine holds (members,
        online count, anchor state, errors in red), a switcher on top to
        focus one network (?net=NAME). Refuses to bind anything but the
        loopback interface; re-reads the state on every refresh.

  cmesh doctor [--json] [--skip-network]
        Check local capability and outbound-network health. Exit codes match
        cmesh probe.

  cmesh check [--state DIR] [--network NAME] [--device-passphrase PASS]
              [--cred-file PATH] [--timeout 5s] [--json]
        Answer one question about THIS device's join state: is it healthy?
        Four sections, one verdict each — the state directory and identity,
        the credential (--cred-file) and the saved renewal record, the
        anchor's discovery channel with its latency, and the relay trunk
        (checked only when one is configured; otherwise the section says
        why it is skipped). Every failing probe carries the next step.
        Exit codes: 0 healthy, 1 warnings, 2 any section failed.

  cmesh relay [--addr :8080] [--path /ws]
        Run the rendezvous server. Only the first and last hop of a transfer
        ever touch it, and it cannot read the traffic.

  cmesh send --relay URL[,URL2,...] --code CODE [--name NAME] [--file PATH]
        Connect as role A, transfer the file or directory (if given), then
        wait for incoming messages until interrupted. While connected, type
        messages on stdin; "/file PATH" offers another file or directory at
        any time. A directory is packed into a tar stream and unpacked by the
        receiver, so the far side sees the tree, not an archive.

  cmesh recv --relay URL[,URL2,...] --code CODE [--name NAME] [--out DIR]
        Connect as role B, receive the file (if one is offered), then wait
        for incoming messages until interrupted.

  cmesh forward [connection flags] -L [bind:]port:host:port [--accept ...]
        Open a local listener and forward each connection to a service the
        peer can reach. Requires the peer to run with --accept and an
        allow-list; nothing is dialled on the peer's behalf without one.
        The local bind defaults to 127.0.0.1: pass 0.0.0.0 explicitly to
        expose it on every interface.

  cmesh init [--state DIR]
        Generate this machine's mesh identity: an Ed25519 key pair whose
        public half derives a 16-character device ID. The private key is
        stored encrypted with a passphrase and never leaves this machine.

  cmesh account create | device-add | authorize | show
        The account is the "same identity, many devices" anchor. create
        generates the account key (keep it on your most trusted machine);
        device-add signs this machine's device ID into the account;
        authorize signs a REMOTE device's public key (the approval half of
        "cmesh join").

  cmesh show-pub
        Print this device's public key — the value the account owner needs
        for "cmesh account authorize".

  cmesh serve-discovery [--addr :8080] [--state DIR]
        Run this machine as a mesh discovery node (it must itself be a
        member). Bootstraps members.json with this device when absent, and
        hot-reloads the file so approvals apply within seconds. Also serves
        the stage-1 pairing relay on the same port.

  cmesh invite --disc host:port [--disc host2:port2]
        Print a join string for this account. It carries no secret: using it
        only lets a device ASK to join (R-1.5).

  cmesh team add --name NAME [--state DIR]
        Create a user group (用户组). The TeamID is the stable identifier;
        the name is display-only and renameable.

  cmesh team list [--state DIR]
        List this account's teams with their device assignments.

  cmesh team rename --team-id ID --name NAME [--state DIR]
        Rename a team. The TeamID does not change, so existing signed
        assignments stay valid.

  cmesh team remove --team-id ID [--state DIR]
        Delete a team. Its devices become 未归属 (unassigned).

  cmesh team assign-device --team-id ID --device DEVICE_ID [--state DIR]
        Place a device into the team. Writes an account-SIGNED team
        assignment to teams.json; the anchor verifies the signature before
        honouring it — a hand-edited file cannot inject membership.

  cmesh team remove-device --team-id ID --device DEVICE_ID [--state DIR]
        Take a device out of its team. It becomes 未归属.

  cmesh cred create --disc host:port [--ttl 8760h] [--max-devices 10]
        Print a TEAM credential: one string a member's device can join with,
        without the owner signing that device by hand. The credential is
        bound to an expiry and a device quota, and it is a SECRET — hand it
        over like a password. The default lifetime is a year, so a device
        that joins under it STAYS in the network (the owner's ruling:
        membership is persistent until the owner turns the key). Pass a
        short --ttl for temporary guests. The summary prints the
        credential's ID — keep it: "cmesh cred revoke --cred-id ID" turns
        the credential off and takes every device that joined under it out
        of the network.

  cmesh cred list --state DIR
        List the network's credentials with their member counts and
        expiries. Where a rotation starts.

  cmesh cred revoke --state DIR --cred-id ID
        Turn a credential off AND remove every device that joined under it.
        The anchor hot-reloads the roster, so the devices leave within a
        second. Account-approved devices and members of other credentials
        are untouched.

  cmesh verify --file PATH [--checksums SHA256SUMS] [--sha256 HEX]
        Check a downloaded binary against the published digest. Reads local
        files only: it never downloads, and never runs what it verifies.

  cmesh join [--endpoint host:port ...] [--listen host:port ...] [--once] <invite-string>
        Join the network announced by an invite: announce on a heartbeat and
        wait until an existing member approves this device's certificate.
        Without --once it keeps running and prints the network view.
        --listen additionally binds direct-link (QUIC) endpoints and serves
        them — what binds is what gets announced, so other members can
        cmesh dial / cmesh mesh ping this device.
        (The invite goes LAST: flag parsing stops at the first positional
        argument, so "join <invite-string> --listen ..." does not parse.)

        One machine can hold SEVERAL networks at once in ONE process, each
        with its own credential and its own device identity:
          cmesh join --state DIR --network team-a=<credential> --network team-b=@/path/cred
        Each named network's state lives in <state>/groups/<name>/ (device
        identity, discovery configuration, inbox). A network whose
        credential the machine already joined re-enters with a bare
        --network <name>, and a join with no network and no credential
        re-enters every network the state directory already holds. Stage
        one is outbound-only: several networks in one process cannot bind
        --listen — a network that needs inbound links runs as its own join
        process until per-handshake certificate routing lands.

  cmesh mesh ping <deviceID>
        Measure direct-link RTT to a member (custom measurement, not ICMP).
        Resolves the target's endpoints from the live member view.

  cmesh dial <deviceID>
        Open a mutually-authenticated channel to a member (device
        certificates are pinned to the member view). Interactive: typed
        lines echo back.
        The path is chosen for you — direct when the member has endpoints
        of its own, relayed through a trunk when it does not (a
        pure-outbound member). The line says which one was used
        ("direct" or "relay via=<id>").

  cmesh msg --text "…" <deviceID>
        Deliver a message to a member. The receiver's join --listen
        process prints it live (📩).

  cmesh send-to --file PATH <deviceID>
        Stream a file to a member over a direct link, sha256-verified.
        The receiver saves it into its inbox (📬).
        A file the receiver already has is NOT replaced: the receiver
        refuses, and says so. Pass --force to replace it deliberately.

  cmesh bench [--size 100MB] [--rate 0] <deviceID>
        Measure bidirectional direct-link throughput without writing a file.
        Size applies to each direction; --rate is bytes per second per
        direction (0 = unlimited). QUIC retransmissions are reported as n/a.

  cmesh run <deviceID> @info | @disk [PATH] | @mem | @cat FILE | @ls [DIR]
              (@cat/@ls read only inside the member's share root)
        Run a built-in read-only verb on a member and print the result.
        Remote exit code propagates.

  cmesh exec [--timeout 30s] <deviceID> -- <program> [args…]
        Run a program on a member, the way ssh runs a command: stdout,
        stderr and the exit code come back. The program is started with
        exactly the words given — there is no shell on the other side —
        in the member's own environment, minus its cmesh secrets.
        --timeout bounds connecting only; the command may run as long as
        it likes, and Ctrl-C here stops it there.
        A background process that keeps the command's output open keeps
        the session open until it exits — point its output somewhere else.
        Exit codes: the program's own; 126 a member started with --no-exec
        (join, serve-discovery); 127 no such program; 2 bad request;
        255 the command could not be run; 130 interrupted.

  cmesh update [--check] [--timeout 10m] <version> <deviceID>
        Tell a member to update its own binary to the release version
        given (e.g. v1.0.1). The member fetches the release from its own
        configured source, verifies it against the release checksums,
        swaps its binary (the previous build is kept beside it as
        <binary>.prev) and ends, so its supervisor starts the new build.
        The member must have been started with --update-ack; a member
        that has not refuses, naming the flag. A member with no
        supervisor must be started again by hand after an update.
        --check stops before the swap: the release is fetched, verified
        and inspected, then deleted — nothing on the member changes.
        The member's progress streams here as it happens. Exit codes:
        0 the update (or the check) is done; 126 the member does not
        take remote updates; anything else, the member's own failure.

  cmesh version

Connection behaviour:
  * --relay accepts a comma-separated list; entries are tried in order, so
    listing a nearby relay first (e.g. one inside your region) keeps latency
    low while a second, foreign relay provides failover.
  * Sessions reconnect automatically: if the relay or the network drops,
    both peers re-dial, re-run the encrypted handshake, and continue.
    A file interrupted mid-flight resumes from the receiver's partial data
    on the next attempt.
  * WebSocket keepalive (20s ping, 60s timeout) detects connections killed
    silently by NAT boxes or proxies.

Environment:
  CMESH_RELAY   default --relay value (comma-separated list allowed)
  CMESH_CODE    default --code value
`)
}

// commonFlags are shared between send and recv.
type commonFlags struct {
	relay      string
	code       string
	name       string
	pairWindow time.Duration
	p2p        bool
	p2pLegacy  bool
	stun       string
	expectSAS  string
}

func addCommon(fs *flag.FlagSet, cf *commonFlags) {
	fs.StringVar(&cf.relay, "relay", envOr("CMESH_RELAY", "ws://127.0.0.1:8080/ws"),
		"relay WebSocket URLs, comma-separated (env CMESH_RELAY)")
	fs.StringVar(&cf.code, "code", os.Getenv("CMESH_CODE"),
		"shared transfer code (env CMESH_CODE)")
	fs.StringVar(&cf.name, "name", hostnameOr("peer"),
		"name advertised to the peer")
	fs.DurationVar(&cf.pairWindow, "pair-window", 0,
		"how long to wait for the partner on one relay before trying the next (0 = wait forever with a single relay, 60s with several; one-shot commands use 25s)")
	// Off by default: measured on loopback the user-space UDP path is ~16x
	// slower than the relay path (13 MiB/s vs 256 MiB/s on a 1 GiB transfer),
	// because it pays a syscall + AEAD operation per 1177-byte datagram while
	// the relay handles 512 KiB frames. The direct path is worth enabling when
	// relay bandwidth or the extra RTT is the binding constraint, which needs
	// a real wide-area link to evaluate.
	fs.BoolVar(&cf.p2p, "p2p", false,
		"try a direct UDP path (QUIC) before using the relay")
	fs.BoolVar(&cf.p2pLegacy, "p2p-legacy", false,
		"use the built-in reliability layer instead of QUIC for the direct path "+
			"(kept for comparison; it loses messages under packet loss)")
	fs.StringVar(&cf.stun, "stun", "",
		"comma-separated STUN servers for candidate discovery (default: built-in list)")
	fs.StringVar(&cf.expectSAS, "expect-sas", "",
		"abort unless the peer's 6-digit short authentication string matches (defends against an active relay)")
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func hostnameOr(def string) string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return def
	}
	return h
}
